"""The state of the server, the schedule, the interests and the settings."""

import zlib
from typing import Any
from urllib.parse import quote

from aiogram import Router
from aiogram.filters import Command, CommandObject
from aiogram.types import CallbackQuery, InlineKeyboardMarkup, Message

from chatradar.bot import views
from chatradar.bot.commands import interest_edit, settings_change
from chatradar.bot.desk import Desk
from chatradar.bot.markup import cut, esc
from chatradar.bot.ui import InterestButton, JobButton, button, confirm, keyboard, redraw, reply

router = Router()


@router.message(Command("status"))
async def show_status(message: Message, desk: Desk) -> None:
    await reply(message, views.status(await desk.control.call("GET", "/v1/status"), desk.zone))


@router.message(Command("media"))
async def show_media(message: Message, desk: Desk) -> None:
    await reply(message, views.media(await desk.control.call("GET", "/v1/media") or []))


# The schedule


def _job_keyboard(jobs: list[dict[str, Any]]) -> InlineKeyboardMarkup:
    rows = []
    for job in jobs:
        turn = ("⏸ выключить", "off") if job.get("enabled") else ("🟢 включить", "on")
        rows.append(
            [
                button(f"▶ {job['name']}", JobButton(action="run", name=job["name"])),
                button(turn[0], JobButton(action=turn[1], name=job["name"])),
            ]
        )
    return keyboard(*rows)


@router.message(Command("jobs"))
async def show_jobs(message: Message, command: CommandObject, desk: Desk, actor: str) -> None:
    name, _, cron = (command.args or "").strip().partition(" ")
    if name and not cron.strip():
        await reply(message, "Нужны имя и время: <code>/jobs имя 0 10 * * 0</code>")
        return
    if name:
        path = f"/v1/jobs/{quote(name, safe='')}"
        await desk.control.call("PATCH", path, json={"cron": cron.strip()}, actor=actor)
    jobs = await desk.control.call("GET", "/v1/jobs") or []
    await reply(message, views.job_list(jobs, desk.zone), _job_keyboard(jobs))


@router.callback_query(JobButton.filter())
async def press_job(query: CallbackQuery, callback_data: JobButton, desk: Desk, actor: str) -> str:
    path = f"/v1/jobs/{quote(callback_data.name, safe='')}"
    if callback_data.action == "run":
        await desk.control.call("POST", f"{path}/run", actor=actor)
        return "Запущено"
    enabled = callback_data.action == "on"
    await desk.control.call("PATCH", path, json={"enabled": enabled}, actor=actor)
    jobs = await desk.control.call("GET", "/v1/jobs") or []
    await redraw(query.message, views.job_list(jobs, desk.zone), _job_keyboard(jobs))
    return "Включено" if enabled else "Выключено"


# The interests


def _key(name: str) -> int:
    return zlib.crc32(name.encode())


async def _show_interests(message: Message, desk: Desk) -> None:
    interests = await desk.control.call("GET", "/v1/interests") or []
    rows = [
        [button(f"🗑 {cut(one['name'], 40)}", InterestButton(key=_key(one["name"])))]
        for one in interests
    ]
    await reply(message, views.interest_list(interests), keyboard(*rows) if rows else None)


@router.message(Command("interests"))
async def interests(message: Message, command: CommandObject, desk: Desk, actor: str) -> None:
    words = (command.args or "").strip()
    if words:
        edit = interest_edit(words)
        if edit is None:
            await reply(message, "Не понял. Пример: <code>/interests аренда: цены на жильё</code>")
            return
        path = f"/v1/interests/{quote(edit.name, safe='')}"
        if edit.action == "describe":
            known = await desk.control.call("GET", "/v1/interests") or []
            old = next((one for one in known if one["name"] == edit.name), {})
            body = {
                "description": edit.text,
                "positive": old.get("positive") or [],
                "negative": old.get("negative") or [],
            }
            await desk.control.call("PUT", path, json=body, actor=actor)
        else:
            body = {"text": edit.text, "positive": edit.action == "positive"}
            await desk.control.call("POST", f"{path}/examples", json=body, actor=actor)
    await _show_interests(message, desk)


@router.callback_query(InterestButton.filter())
async def delete_interest(
    query: CallbackQuery, callback_data: InterestButton, desk: Desk, actor: str
) -> str | None:
    known = await desk.control.call("GET", "/v1/interests") or []
    name = next((one["name"] for one in known if _key(one["name"]) == callback_data.key), None)
    if name is None:
        return "Этой темы уже нет"

    async def action() -> str:
        await desk.control.call("DELETE", f"/v1/interests/{quote(name, safe='')}", actor=actor)
        return f"Тема «{esc(name)}» удалена."

    await confirm(query.message, desk, f"Удалить тему «{esc(name)}»?", ("Удалить", action))
    return None


# The settings


@router.message(Command("settings"))
async def settings(message: Message, command: CommandObject, desk: Desk, actor: str) -> None:
    words = (command.args or "").strip()
    if not words:
        await reply(message, views.settings(await desk.control.call("GET", "/v1/settings")))
        return
    change = settings_change(words)
    if change is None:
        await reply(message, "Не понял. Что можно изменить, показывает /settings")
        return

    async def action() -> str:
        body = {**change, "confirm": True}
        return views.settings(
            await desk.control.call("PATCH", "/v1/settings", json=body, actor=actor)
        )

    warning = ""
    if change.get("digest_mode") == "auto":
        warning = " Дайджесты будут выходить в канал без вашей кнопки."
    text = f"Изменить: <code>{esc(words)}</code>?{warning}"
    await confirm(message, desk, text, ("Изменить", action))
