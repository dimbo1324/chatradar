"""What comes from the other services: alerts, drafts for the owner and digests for the channel."""

import asyncio
import logging
from datetime import UTC, datetime, timedelta
from typing import Any
from zoneinfo import ZoneInfo

from aiogram import Bot
from aiogram.exceptions import (
    TelegramAPIError,
    TelegramNetworkError,
    TelegramRetryAfter,
    TelegramServerError,
)
from aiogram.types import InlineKeyboardMarkup
from aiohttp import ClientConnectorError

from chatradar.bot.digests import digest_keyboard
from chatradar.bot.journal import Post, PostJournal
from chatradar.bot.markup import split_html
from chatradar.bot.ui import send
from chatradar.bot.views import alert, digest_draft, digest_post
from chatradar.common.events import Event, Postpone, Retry
from chatradar.common.http import ApiClient, ApiError

log = logging.getLogger(__name__)

# After a long sleep of the server nobody needs the alerts of last week.
ALERT_AGE = timedelta(days=1)


class Messenger:
    def __init__(
        self,
        bot: Bot,
        control: ApiClient,
        owners: frozenset[int],
        zone: ZoneInfo,
        journal: PostJournal,
    ) -> None:
        self._bot = bot
        self._control = control
        self._owners = owners
        self._zone = zone
        self._journal = journal

    async def _tell(self, text: str, markup: InlineKeyboardMarkup | None = None) -> bool:
        """False when nobody has got it and it makes sense to try later."""
        delivered = temporary = False
        for owner in self._owners:
            try:
                await send(self._bot, owner, text, markup)
                delivered = True
            except (TelegramNetworkError, TelegramServerError, TelegramRetryAfter):
                temporary = True
            except TelegramAPIError as error:
                # An owner who has not started the bot, for instance.
                log.warning(
                    "owner not told", extra={"user_id": owner, "code": type(error).__name__}
                )
        return delivered or not temporary

    async def on_alert(self, event: Event) -> None:
        if datetime.now(UTC) - event.ts > ALERT_AGE:
            return
        if not await self._tell(alert(event.payload)):
            raise Retry("telegram_unavailable")

    async def on_digest(self, event: Event) -> None:
        digest_id = int(event.payload["digest_id"])
        try:
            digest = await self._control.call("GET", f"/v1/digests/{digest_id}")
        except ApiError as error:
            if error.status == 404:
                return
            raise Retry(error.code) from None
        if event.type == "digest.publish":
            await self._publish(event, digest)
        elif digest["status"] == "draft":
            if not await self._tell(digest_draft(digest, self._zone), digest_keyboard(digest)):
                raise Retry("telegram_unavailable")

    async def _publish(self, event: Event, digest: dict[str, Any]) -> None:
        digest_id = digest["id"]
        if digest["status"] != "approved":
            # Published by the first delivery of this event.
            return
        try:
            post = self._journal.load(digest_id)
        except ValueError:
            await self._tell(
                f"🚨 Дайджест №{digest_id} не опубликован: повреждён журнал публикации."
            )
            return
        if not post.complete:
            if post.in_doubt and post.event_id == event.id:
                await self._tell_doubt(digest_id, post)
                return
            if not await self._send(event, digest, post):
                return
        try:
            await self._control.call(
                "POST", f"/v1/digests/{digest_id}/published", json={"message_ids": post.sent}
            )
        except ApiError as error:
            # Next time only the report is repeated.
            raise Retry(error.code) from None
        log.info("digest published", extra={"digest_id": digest_id, "messages": len(post.sent)})
        await self._tell(f"✅ Дайджест №{digest_id} опубликован.")

    async def _send(self, event: Event, digest: dict[str, Any], post: Post) -> bool:
        """Sends the parts that are not out yet. False when the owner has to decide."""
        digest_id = digest["id"]
        parts = split_html(digest_post(digest))
        for part in parts[len(post.sent) :]:
            post.event_id, post.in_doubt = event.id, True
            self._journal.save(digest_id, post)
            try:
                message = await self._bot.send_message(digest["target"], part)
            except (TelegramNetworkError, TelegramServerError) as error:
                if isinstance(error.__cause__ or error.__context__, ClientConnectorError):
                    # There was no connection at all, so nothing was sent.
                    self._not_sent(digest_id, post)
                    raise Retry("no_connection") from None
                await self._tell_doubt(digest_id, post)
                return False
            except TelegramRetryAfter as error:
                self._not_sent(digest_id, post)
                raise Postpone(error.retry_after + 1) from None
            except TelegramAPIError as error:
                self._not_sent(digest_id, post)
                log.error(
                    "digest refused",
                    extra={"digest_id": digest_id, "code": type(error).__name__},
                )
                await self._tell(
                    f"🚨 Telegram не принял дайджест №{digest_id}. Проверьте канал и права бота в "
                    "нём, затем нажмите «Опубликовать ещё раз»: /digests"
                )
                return False
            post.sent.append(message.message_id)
            post.in_doubt = False
            post.complete = len(post.sent) == len(parts)
            self._journal.save(digest_id, post)
            await asyncio.sleep(1)
        return True

    def _not_sent(self, digest_id: int, post: Post) -> None:
        post.in_doubt = False
        self._journal.save(digest_id, post)

    async def _tell_doubt(self, digest_id: int, post: Post) -> None:
        await self._tell(
            f"⚠️ Связь прервалась, и неизвестно, вышла ли часть {len(post.sent) + 1} дайджеста "
            f"№{digest_id}. Проверьте канал. Если её там нет, нажмите «Опубликовать ещё раз» "
            "(/digests): продолжу с этой части."
        )
