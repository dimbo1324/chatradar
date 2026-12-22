"""Drafts of digests: rate, change, publish."""

from typing import Any

from aiogram import F, Router
from aiogram.filters import Command, CommandObject
from aiogram.fsm.context import FSMContext
from aiogram.fsm.state import State, StatesGroup
from aiogram.types import CallbackQuery, InlineKeyboardMarkup, Message

from chatradar.bot import views
from chatradar.bot.commands import edited_item, period_and_target
from chatradar.bot.desk import Desk
from chatradar.bot.markup import esc
from chatradar.bot.ui import DigestButton, button, confirm, drop_buttons, keyboard, reply

router = Router()

LISTED = 10


class Edit(StatesGroup):
    text = State()


def digest_keyboard(digest: dict[str, Any]) -> InlineKeyboardMarkup:
    count, status = len(digest.get("items") or []), digest["status"]

    def act(text: str, action: str, item: int = 0):
        data = DigestButton(action=action, id=digest["id"], item=item, count=count)
        return button(text, data)

    rows = []
    for item in range(1, count + 1):
        row = [act(f"👍 {item}", "like", item), act(f"👎 {item}", "dislike", item)]
        if status == "draft":
            row += [act(f"✏️ {item}", "edit", item), act(f"✖️ {item}", "remove", item)]
        rows.append(row)
    if status == "draft":
        rows.append([act("✏️ Заголовок", "edit"), act("⛔ Отклонить", "reject")])
        rows.append([act("✅ Опубликовать", "publish")])
    elif status == "approved":
        rows.append([act("✅ Опубликовать ещё раз", "publish")])
    return keyboard(*rows)


async def _show(message: Message, desk: Desk, digest: dict[str, Any]) -> None:
    await reply(message, views.digest_draft(digest, desk.zone), digest_keyboard(digest))


@router.message(Command("digest"))
async def build(message: Message, command: CommandObject, desk: Desk, actor: str) -> None:
    period, target = period_and_target(command.args or "")
    body = {"period": period or "week", "target": target}
    await desk.control.call("POST", "/v1/digests", json=body, actor=actor)
    await reply(message, "Собираю черновик, пришлю его сюда через несколько минут.")


@router.message(Command("digests"))
async def show_list(message: Message, desk: Desk) -> None:
    digests = (await desk.control.call("GET", "/v1/digests") or [])[:LISTED]
    buttons = [
        button(f"№{digest['id']}", DigestButton(action="show", id=digest["id"]))
        for digest in digests
    ]
    rows = [buttons[start : start + 5] for start in range(0, len(buttons), 5)]
    markup = keyboard(*rows) if rows else None
    await reply(message, views.digest_list(digests, desk.zone), markup)


@router.callback_query(DigestButton.filter())
async def press(
    query: CallbackQuery, callback_data: DigestButton, desk: Desk, actor: str, state: FSMContext
) -> str | None:
    message, item, path = query.message, callback_data.item, f"/v1/digests/{callback_data.id}"
    digest = await desk.control.call("GET", path)
    if callback_data.action == "show":
        await _show(message, desk, digest)
        return None
    if callback_data.count != len(digest.get("items") or []):
        await drop_buttons(message)
        await _show(message, desk, digest)
        return "Черновик с тех пор изменился, вот новый"
    match callback_data.action:
        case "like" | "dislike":
            verdict = 1 if callback_data.action == "like" else -1
            body = {"item": item, "verdict": verdict}
            await desk.control.call("POST", f"{path}/feedback", json=body, actor=actor)
            return "Учту"
        case "remove":
            digest = await desk.control.call("POST", f"{path}/items/{item}/remove", actor=actor)
            await drop_buttons(message)
            await _show(message, desk, digest)
        case "edit":
            await state.set_state(Edit.text)
            await state.set_data({"id": digest["id"], "item": item, "count": callback_data.count})
            await reply(
                message,
                f"Пришлите новый текст пункта {item}: первая строка — заголовок, остальное — "
                "текст. Ссылки останутся. Передумали — /cancel"
                if item
                else "Пришлите новый заголовок дайджеста. Передумали — /cancel",
            )
        case "reject":
            await _ask_to_reject(message, desk, digest, actor)
        case "publish":
            await _ask_to_publish(message, desk, digest, actor)
    return None


async def _ask_to_reject(message: Message, desk: Desk, digest: dict[str, Any], actor: str) -> None:
    async def action() -> str:
        await desk.control.call("POST", f"/v1/digests/{digest['id']}/reject", actor=actor)
        return f"⛔ Дайджест №{digest['id']} отклонён."

    text = f"Отклонить дайджест №{digest['id']}? Вернуть его будет нельзя."
    await confirm(message, desk, text, ("Отклонить", action))


async def _ask_to_publish(message: Message, desk: Desk, digest: dict[str, Any], actor: str) -> None:
    target = digest.get("target")
    if not target:
        target = (await desk.control.call("GET", "/v1/settings")).get("digest_target")
    if not target:
        await reply(message, "Сначала задайте канал: <code>/settings target @канал</code>")
        return

    async def action() -> str:
        await desk.control.call("POST", f"/v1/digests/{digest['id']}/publish", actor=actor)
        return f"⏳ Дайджест №{digest['id']} отправлен на публикацию."

    text = f"Опубликовать дайджест №{digest['id']} в {esc(target)}?"
    await confirm(message, desk, text, ("Опубликовать", action))


@router.message(Edit.text, F.text, ~F.text.startswith("/"))
async def save_edit(message: Message, desk: Desk, actor: str, state: FSMContext) -> None:
    wanted = await state.get_data()
    path = f"/v1/digests/{wanted['id']}"
    digest = await desk.control.call("GET", path)
    title, items = digest.get("title") or "", digest.get("items") or []
    if len(items) != wanted["count"]:
        await state.clear()
        await reply(message, "Черновик с тех пор изменился. Вот он, попробуйте ещё раз.")
        await _show(message, desk, digest)
        return
    first, rest = edited_item(message.text or "")
    if wanted["item"]:
        item = items[wanted["item"] - 1]
        # One line alone is a new text under the old title.
        item["title"], item["text"] = (first, rest) if rest else (item["title"], first)
    else:
        title = first
    body = {"title": title, "items": items}
    digest = await desk.control.call("PUT", f"{path}/content", json=body, actor=actor)
    await state.clear()
    await _show(message, desk, digest)
