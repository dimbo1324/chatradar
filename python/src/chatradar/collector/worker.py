"""One chat: catching up, live messages, the walk into the past, the recheck."""

import asyncio
import logging
from collections.abc import Callable
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

from pydantic import BaseModel

from chatradar.collector.archive import ChatArchive
from chatradar.collector.gateway import ChatInfo, Gateway
from chatradar.collector.mapper import is_real_edit, map_edit, map_message
from chatradar.collector.media import MediaQueue, MediaRule
from chatradar.collector.recheck import compare
from chatradar.collector.records import Record, delete_record, media_saved_record
from chatradar.common.events import utc_now, utc_text

log = logging.getLogger(__name__)

# Pages of history read before they are written: a month is rewritten for each such step.
HISTORY_PAGES = 20
# More live messages than this wait only when the chat is not opened yet; catching up reads them.
BUFFER_LIMIT = 2000


class ChatEntry(BaseModel):
    """A chat of the owner's list, the part of `Chat` the collector needs."""

    ref: str
    chat_id: int | None = None
    enabled: bool = True


async def in_thread[**P, T](function: Callable[P, T], *args: P.args, **kwargs: P.kwargs) -> T:
    """Like asyncio.to_thread, but being cancelled waits for the end: a write is never abandoned."""
    task = asyncio.create_task(asyncio.to_thread(function, *args, **kwargs))
    try:
        return await asyncio.shield(task)
    except asyncio.CancelledError:
        await asyncio.wait({task})
        raise


class ChatWorker:
    def __init__(
        self,
        entry: ChatEntry,
        root: Path,
        gateway: Gateway,
        queue: MediaQueue,
        rule: MediaRule,
        part_bytes: int,
    ) -> None:
        self.entry = entry
        self.info: ChatInfo | None = None
        self.archive: ChatArchive | None = None
        # A short fixed code for the owner; empty when all is well.
        self.problem = ""
        self.retry_at = 0.0
        self.synced_at = 0.0
        self._root = root
        self._gateway = gateway
        self._queue = queue
        self._rule = rule
        self._part_bytes = part_bytes
        self._writing = asyncio.Lock()
        self._ready = False
        self._new: dict[int, Record] = {}
        self._changes: list[Record] = []

    # Status

    @property
    def phase(self) -> str:
        if not self.entry.enabled:
            return "paused"
        if self.problem in ("no_access", "not_member"):
            return "no_access"
        if self.archive is None:
            return "recover"
        if not self._ready:
            return "catch_up"
        return "live" if self.archive.state.backfill.done else "head_backfill"

    @property
    def live(self) -> bool:
        return self.entry.enabled and self.archive is not None and self._ready

    def status(self, paused: bool) -> dict[str, Any]:
        state = self.archive.state if self.archive else None
        return {
            "ref": self.entry.ref,
            "chat_id": self.info.chat_id if self.info else self.entry.chat_id,
            "title": self.info.title if self.info else "",
            "username": (self.info.username or "") if self.info else "",
            "kind": self.info.kind if self.info else "",
            "phase": "paused" if paused else self.phase,
            "last_msg_id": state.last_id if state else 0,
            "problem": self.problem,
        }

    # Opening and catching up

    async def resolve(self) -> ChatInfo:
        self.info = await self._gateway.resolve(self.entry.ref, self.entry.chat_id)
        return self.info

    async def open(self) -> None:
        """Recovers the folder of the chat. After resolve()."""
        info = self._known_info()
        async with self._writing:
            self._ready = False
            self.archive = await in_thread(
                ChatArchive.open,
                self._root,
                info.chat_id,
                info.title,
                info.username,
                self._part_bytes,
            )
            await self._begin_history(info, self.archive)

    async def _begin_history(self, info: ChatInfo, archive: ChatArchive) -> None:
        """Up to head_id the history is read backwards, what is newer is catching up."""
        state = archive.state
        if state.backfill.started_at is not None or state.backfill.done:
            return
        if state.last_id:
            # An archive whose state was lost: what is older than it is not fetched again.
            head = state.last_id
            firsts = [chunk.first_id for chunk in state.chunks.values() if chunk.first_id]
            before = min(firsts, default=head + 1)
        else:
            head = await self._gateway.newest_id(info)
            before = head + 1
            state.last_id = head
        state.backfill.head_id = head
        state.backfill.oldest_done_id = before
        state.backfill.started_at = utc_now()
        state.backfill.done = before <= state.floor_id + 1
        await in_thread(archive.save)

    def close(self) -> None:
        """Forgets what is known of the files, so that the next pass opens them again."""
        self.archive = None
        self._ready = False

    def fall_behind(self) -> None:
        """Updates were missed: live messages wait until the chat has caught up."""
        self._ready = False

    async def catch_up(self) -> None:
        """Everything after the last message of the archive."""
        info, archive = self._known_info(), self._opened()
        async with self._writing:
            while page := await self._gateway.newer(info, archive.state.last_id):
                records = self._map(page, info)
                await in_thread(archive.append, records)
            self._ready = True
            self.problem = ""
            await self._save_phase(archive)
        await self.flush()

    async def _save_phase(self, archive: ChatArchive) -> None:
        if archive.state.phase != self.phase:
            archive.state.phase = self.phase
            await in_thread(archive.save)

    def _known_info(self) -> ChatInfo:
        if self.info is None:
            raise RuntimeError("the chat is not resolved")
        return self.info

    def _opened(self) -> ChatArchive:
        if self.archive is None:
            raise RuntimeError("the chat is not opened")
        return self.archive

    def _map(self, messages: list[Any], info: ChatInfo) -> list[Record]:
        records = [map_message(message, info.chat_id, info.username) for message in messages]
        # Queued before the messages are written: after a crash nothing is forgotten.
        self._queue.add(records, self._rule)
        return records

    # Live

    def on_new(self, message: Any) -> None:
        if self.info is None:
            return
        if len(self._new) >= BUFFER_LIMIT and not self._ready:
            self._new.clear()
        self._new[message.id] = map_message(message, self.info.chat_id, self.info.username)

    def on_edit(self, message: Any) -> None:
        if self.info and is_real_edit(message):
            self._changes.append(map_edit(message, self.info.chat_id, "event"))

    def on_delete(self, msg_ids: list[int]) -> None:
        if self.info and msg_ids:
            now = utc_now()
            self._changes.append(delete_record(self.info.chat_id, sorted(msg_ids), "event", now))

    async def flush(self) -> None:
        """Writes what came since the last time. What cannot be written stays for the next time."""
        if not self._ready or not (self._new or self._changes):
            return
        async with self._writing:
            archive = self.archive
            if archive is None or not self._ready:
                return
            last_id = archive.state.last_id
            new, changes = dict(self._new), list(self._changes)
            # What is not after the last message was read by catching up already.
            records = [new[key] for key in sorted(new) if key > last_id]
            self._queue.add(records, self._rule)
            await in_thread(archive.append, records + changes)
            for key in new:
                self._new.pop(key, None)
            del self._changes[: len(changes)]

    # History

    @property
    def has_history(self) -> bool:
        return self.live and not self._opened().state.backfill.done

    async def read_history(self) -> None:
        """One step into the past."""
        info, archive = self._known_info(), self._opened()
        state = archive.state
        before, done = state.backfill.oldest_done_id, False
        messages: list[Any] = []
        for _ in range(HISTORY_PAGES):
            page = await self._gateway.older(info, before, state.floor_id)
            if not page:
                done = True
                break
            messages += page
            before = page[-1].id
        records = self._map(messages, info)
        async with self._writing:
            if self.archive is not archive:
                # Opened anew meanwhile: this step belongs to the old state.
                return
            await in_thread(archive.merge_history, records, before, done)
            await self._save_phase(archive)
        log.info(
            "history read",
            extra={"chat_id": info.chat_id, "messages": len(messages), "done": done},
        )

    # Recheck

    async def recheck(self, days: int) -> None:
        """Compares the last days of the archive with the chat."""
        info, archive = self._known_info(), self._opened()
        state = archive.state
        await self.flush()
        newest = state.last_id
        since = datetime.now(UTC).replace(microsecond=0) - timedelta(days=days)
        found: dict[int, Any] = {}
        before = 0
        while page := await self._gateway.older(info, before, state.floor_id):
            found |= {message.id: message for message in page if message.date >= since}
            before = page[-1].id
            if page[-1].date < since:
                break
        backfill = state.backfill
        oldest = 1 if backfill.done else backfill.oldest_done_id
        async with self._writing:
            if self.archive is not archive:
                return
            known = await in_thread(archive.known_since, utc_text(since))
            texts = {key: message.message or "" for key, message in found.items()}
            differences = compare(known, texts, oldest, newest)
            missing = self._map([found[key] for key in differences.missing], info)
            changes = [map_edit(found[key], info.chat_id, "recheck") for key in differences.edited]
            if differences.deleted:
                changes.append(
                    delete_record(info.chat_id, differences.deleted, "recheck", utc_now())
                )
            await in_thread(archive.merge, missing)
            await in_thread(archive.append, changes)
            state.last_recheck_at = utc_now()
            await in_thread(archive.save)
        log.info(
            "rechecked",
            extra={
                "chat_id": info.chat_id,
                "deleted": len(differences.deleted),
                "edited": len(differences.edited),
                "missing": len(missing),
            },
        )

    # Media

    async def save_media(self, msg_id: int, file: str) -> None:
        record = media_saved_record(self._known_info().chat_id, msg_id, file, utc_now())
        async with self._writing:
            await in_thread(self._opened().append, [record])
