"""The chats the collector reads."""

from typing import Any

from aiogram import Router
from aiogram.filters import Command, CommandObject
from aiogram.types import CallbackQuery, InlineKeyboardMarkup, Message

from chatradar.bot.desk import Desk
from chatradar.bot.lookup import find_chats
from chatradar.bot.markup import cut, esc
from chatradar.bot.ui import ChatButton, button, confirm, keyboard, redraw, reply
from chatradar.bot.views import chat_card, chat_list, chat_name

router = Router()

# Telegram draws at most a hundred buttons.
MAX_BUTTONS = 90
# The index of a big chat is not removed at once, and an interrupted request changes nothing.
PURGE_SECONDS = 900


def _list_keyboard(chats: list[dict[str, Any]]) -> InlineKeyboardMarkup | None:
    rows = [
        [button(cut(chat_name(chat), 40), ChatButton(action="open", id=chat["id"]))]
        for chat in chats[:MAX_BUTTONS]
    ]
    return keyboard(*rows) if rows else None


def _card_keyboard(chat: dict[str, Any]) -> InlineKeyboardMarkup:
    def act(text: str, action: str):
        return button(text, ChatButton(action=action, id=chat["id"]))

    pause = act("⏸ Пауза", "pause") if chat["enabled"] else act("▶ Продолжить", "resume")
    lock = (
        act("🔓 Любая модель", "unlock")
        if chat["local_only"]
        else act("🔒 Только локальная модель", "lock")
    )
    return keyboard(
        [pause, act("🔁 Перепроверить", "recheck")],
        [lock],
        [act("🗑 Удалить", "delete"), act("← К списку", "list")],
    )


@router.message(Command("chats"))
async def show_chats(message: Message, desk: Desk) -> None:
    chats = await desk.control.call("GET", "/v1/chats") or []
    await reply(message, chat_list(chats), _list_keyboard(chats))


@router.message(Command("add"))
async def add_chat(message: Message, command: CommandObject, desk: Desk, actor: str) -> None:
    ref = (command.args or "").strip()
    if not ref:
        await reply(message, "Напишите ссылку или имя: <code>/add @имя</code>")
        return
    body = {"ref": ref, "local_only": False, "tags": [], "lang_hint": ""}
    chat = await desk.control.call("POST", "/v1/chats", json=body, actor=actor)
    await reply(
        message, "✅ Чат добавлен.\n\n" + chat_card(chat, desk.zone), _card_keyboard(chat)
    )


@router.message(Command("pause", "resume"))
async def pause_or_resume(
    message: Message, command: CommandObject, desk: Desk, actor: str
) -> None:
    resume = command.command == "resume"
    words = (command.args or "").strip()
    if not words:
        path = "/v1/collector/resume" if resume else "/v1/collector/pause"
        await desk.control.call("POST", path, actor=actor)
        await reply(message, "▶ Сбор продолжается." if resume else "⏸ Сбор остановлен: /resume")
        return
    found = find_chats(await desk.control.call("GET", "/v1/chats") or [], words)
    if not found:
        await reply(message, "Такого чата в списке нет: /chats")
        return
    if len(found) > 1:
        await reply(message, "Подходят несколько чатов, выберите:", _list_keyboard(found))
        return
    chat = await desk.control.call(
        "PATCH", f"/v1/chats/{found[0]['id']}", json={"enabled": resume}, actor=actor
    )
    await reply(message, chat_card(chat, desk.zone), _card_keyboard(chat))


@router.callback_query(ChatButton.filter())
async def press(
    query: CallbackQuery, callback_data: ChatButton, desk: Desk, actor: str
) -> str | None:
    message, path = query.message, f"/v1/chats/{callback_data.id}"
    changes = {
        "pause": {"enabled": False},
        "resume": {"enabled": True},
        "lock": {"local_only": True},
    }
    if change := changes.get(callback_data.action):
        chat = await desk.control.call("PATCH", path, json=change, actor=actor)
        await redraw(message, chat_card(chat, desk.zone), _card_keyboard(chat))
        return "Готово"
    if callback_data.action == "recheck":
        await desk.control.call("POST", f"{path}/recheck", json={}, actor=actor)
        return "Коллектор перечитает последние дни"
    chats = await desk.control.call("GET", "/v1/chats") or []
    if callback_data.action == "list":
        await redraw(message, chat_list(chats), _list_keyboard(chats))
        return None
    chat = next((chat for chat in chats if chat["id"] == callback_data.id), None)
    if chat is None:
        return "Этого чата больше нет в списке"
    if callback_data.action == "open":
        await redraw(message, chat_card(chat, desk.zone), _card_keyboard(chat))
    elif callback_data.action == "delete":
        await _ask_to_delete(message, desk, chat, actor)
    elif callback_data.action == "unlock":
        await _ask_to_unlock(message, desk, chat, actor)
    return None


async def _ask_to_unlock(message: Message, desk: Desk, chat: dict[str, Any], actor: str) -> None:
    async def action() -> str:
        body = {"local_only": False}
        await desk.control.call("PATCH", f"/v1/chats/{chat['id']}", json=body, actor=actor)
        return "🔓 Чат доступен любой модели."

    text = f"Сообщения чата «{esc(chat_name(chat))}» сможет читать облачная модель. Разрешить?"
    await confirm(message, desk, text, ("Разрешить", action))


async def _ask_to_delete(message: Message, desk: Desk, chat: dict[str, Any], actor: str) -> None:
    def remove(purge: bool, done: str):
        async def action() -> str:
            body = {"confirm": True, "purge": purge}
            await desk.control.call(
                "DELETE",
                f"/v1/chats/{chat['id']}",
                json=body,
                actor=actor,
                timeout=PURGE_SECONDS,
            )
            return done

        return action

    await confirm(
        message,
        desk,
        f"Удалить чат «{esc(chat_name(chat))}»? Файлы архива останутся в любом случае.",
        ("Убрать из списка", remove(False, "Чат убран из списка, найденное осталось в поиске.")),
        ("Убрать вместе с поиском", remove(True, "Чат убран из списка и из поиска.")),
    )
