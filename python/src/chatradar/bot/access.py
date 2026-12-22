"""Who may talk to the bot, and what the owner sees when something fails."""

import logging
import time
from collections.abc import Awaitable, Callable
from contextlib import suppress
from typing import Any

from aiogram import BaseMiddleware
from aiogram.enums import ChatType
from aiogram.exceptions import TelegramAPIError
from aiogram.types import CallbackQuery, Message, TelegramObject

from chatradar.bot.views import error_text
from chatradar.common.http import ApiClient, ApiError

log = logging.getLogger(__name__)

NOTE_SECONDS = 3600
MAX_STRANGERS = 1000

Next = Callable[[TelegramObject, dict[str, Any]], Awaitable[Any]]


class OwnerOnly(BaseMiddleware):
    """Strangers get silence and a record in the journal. In groups the bot is silent to all."""

    def __init__(self, owners: frozenset[int], control: ApiClient) -> None:
        self._owners = owners
        self._control = control
        self._noted: dict[int, float] = {}

    async def __call__(self, handler: Next, event: TelegramObject, data: dict[str, Any]) -> Any:
        user, chat = data.get("event_from_user"), data.get("event_chat")
        if user is None:
            return None
        if user.id not in self._owners:
            await self._note(user.id)
            return None
        if chat is None or chat.type != ChatType.PRIVATE:
            return None
        data["actor"] = f"tg:{user.id}"
        return await handler(event, data)

    async def _note(self, user_id: int) -> None:
        """Once an hour for each, so that nobody can flood the journal."""
        now = time.monotonic()
        self._noted = {key: at for key, at in self._noted.items() if now - at < NOTE_SECONDS}
        if user_id in self._noted or len(self._noted) >= MAX_STRANGERS:
            return
        self._noted[user_id] = now
        log.warning("a stranger wrote to the bot", extra={"user_id": user_id})
        body = {"action": "bot.access", "result": "denied", "params": {"user_id": user_id}}
        with suppress(ApiError):
            await self._control.call("POST", "/v1/audit", json=body, actor=f"tg:{user_id}")


class Guard(BaseMiddleware):
    """Turns errors into answers. A text returned by the handler of a button is shown as a toast."""

    async def __call__(self, handler: Next, event: TelegramObject, data: dict[str, Any]) -> Any:
        if isinstance(event, CallbackQuery) and not isinstance(event.message, Message):
            await event.answer("Сообщение устарело, повторите команду.")
            return None
        if isinstance(event, Message) and (event.text or "").startswith("/"):
            # A command ends an unfinished dialogue.
            await data["state"].clear()
        toast = None
        try:
            toast = await handler(event, data)
        except ApiError as error:
            log.warning("request failed", extra={"code": error.code, "status": error.status})
            await self._tell(event, error_text(error))
        except Exception as error:
            log.error("handler failed", exc_info=error)
            await self._tell(event, "Что-то пошло не так. Подробности в журнале сервиса bot.")
        if isinstance(event, CallbackQuery):
            # Without an answer the button would go on spinning.
            with suppress(TelegramAPIError):
                await event.answer(toast if isinstance(toast, str) else None)
        return None

    @staticmethod
    async def _tell(event: TelegramObject, text: str) -> None:
        message = event.message if isinstance(event, CallbackQuery) else event
        if isinstance(message, Message):
            with suppress(TelegramAPIError):
                await message.answer(text)
