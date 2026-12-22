"""The collector: the account, the list of chats and the loops that serve them."""

import asyncio
import json
import logging
import shutil
import time
from collections.abc import Awaitable, Callable
from datetime import datetime, timedelta
from typing import Any
from zoneinfo import ZoneInfo

from pydantic import TypeAdapter

from chatradar.collector.archive import ArchiveError, note_unrouted
from chatradar.collector.files import (
    ArchiveLock,
    ArchiveLocked,
    atomic_write,
    replace,
    temporary_path,
)
from chatradar.collector.gateway import AccessError, Gateway, LoginResult, SignedOut
from chatradar.collector.layout import LOCK_FILE, UNROUTED_FILE
from chatradar.collector.media import MediaItem, MediaQueue, MediaRule, media_name
from chatradar.collector.records import delete_record
from chatradar.collector.settings import CollectorSettings
from chatradar.collector.state import StateUnreadable
from chatradar.collector.worker import ChatEntry, ChatWorker, in_thread
from chatradar.common.events import utc_now, utc_text
from chatradar.common.http import ApiClient, ApiError
from chatradar.common.service import Runtime

log = logging.getLogger(__name__)

# How often a chat is asked for new messages besides the updates.
SYNC_SECONDS = 600
PASS_SECONDS = 60
FLUSH_SECONDS = 2
LIST_SECONDS = 60
STATUS_SECONDS = 10
RETRY_ACCESS_SECONDS = 3600
RETRY_SECONDS = 60
RECHECK_CHECK_SECONDS = 300

_CHATS = TypeAdapter(list[ChatEntry])


class Collector:
    def __init__(self, runtime: Runtime, settings: CollectorSettings, control: ApiClient) -> None:
        self._runtime = runtime
        self._bus = runtime.bus
        self._settings = settings
        self._control = control
        self._gateway = Gateway(settings, self._on_update, self._on_flood)
        self._root = settings.archive_dir
        self._queue = MediaQueue(settings.state_dir / "media.sqlite3")
        self._rule = MediaRule(
            frozenset(kind.strip() for kind in settings.media_types.split(",") if kind.strip()),
            settings.media_max_mb * 1024 * 1024,
        )
        self._workers: dict[str, ChatWorker] = {}
        self._paused_file = settings.state_dir / "paused"
        self._paused = self._paused_file.exists()
        self._wake = asyncio.Event()
        self._reload = asyncio.Event()
        self._rechecks: asyncio.Queue[tuple[int, int]] = asyncio.Queue()
        self._told: set[str] = set()

    async def run(self) -> None:
        await self._bus.serve("ctl.collector.>", self._on_command)
        self._apply_chats(self._cached_chats())
        loops = (
            self._account_loop,
            self._list_loop,
            self._sync_loop,
            self._flush_loop,
            self._history_loop,
            self._recheck_loop,
            self._media_loop,
            self._status_loop,
        )
        try:
            async with asyncio.TaskGroup() as group:
                tasks = [group.create_task(loop()) for loop in loops]
                await self._runtime.stop.wait()
                for task in tasks:
                    task.cancel()
        finally:
            for worker in self._workers.values():
                await self._guard(worker, worker.flush)
            await self._gateway.close()
            self._queue.close()

    @property
    def _active(self) -> bool:
        return self._gateway.signed_in.is_set() and not self._paused

    async def _tell_once(self, level: str, code: str, text: str) -> None:
        """One alert for one trouble, until it is over."""
        if code not in self._told:
            self._told.add(code)
            await self._bus.alert(level, code, text)

    async def _guard(self, worker: ChatWorker, action: Callable[[], Awaitable[None]]) -> bool:
        """One chat in trouble must not stop the others."""
        if await self._attempt(worker, action):
            return True
        # The next pass of catching up decides when the chat is tried again.
        self._wake.set()
        return False

    async def _attempt(self, worker: ChatWorker, action: Callable[[], Awaitable[None]]) -> bool:
        chat_id = worker.info.chat_id if worker.info else worker.entry.chat_id
        try:
            await action()
        except SignedOut:
            await self._on_signed_out()
            return False
        except AccessError as error:
            if worker.problem != error.code:
                log.warning("no access to a chat", extra={"chat_id": chat_id, "code": error.code})
                if worker.archive:
                    await self._bus.alert(
                        "warning",
                        "no_access",
                        "Коллектор потерял доступ к одному из чатов. Подробности: /chats.",
                        {"chat_id": chat_id},
                    )
            worker.problem = error.code
            worker.retry_at = time.monotonic() + RETRY_ACCESS_SECONDS
            worker.fall_behind()
            return False
        except (ArchiveError, StateUnreadable, OSError, ValueError) as error:
            # A broken connection is an OSError as well, but it is not the fault of the files.
            broken = isinstance(error, ConnectionError | TimeoutError)
            worker.problem = "telegram_error" if broken else "archive_error"
            worker.retry_at = time.monotonic() + RETRY_SECONDS
            log.error("chat failed", extra={"chat_id": chat_id}, exc_info=error)
            if broken:
                worker.fall_behind()
            else:
                worker.close()
            return False
        except Exception as error:
            worker.problem = "telegram_error"
            worker.retry_at = time.monotonic() + RETRY_SECONDS
            worker.fall_behind()
            log.error("chat failed", extra={"chat_id": chat_id}, exc_info=error)
            return False
        return True

    # The account

    async def _account_loop(self) -> None:
        while True:
            if not self._gateway.connected:
                for worker in self._workers.values():
                    worker.fall_behind()
                try:
                    await self._gateway.connect()
                except Exception as error:
                    log.warning("no connection to telegram", extra={"code": type(error).__name__})
                    await asyncio.sleep(30)
                    continue
                if self._gateway.signed_in.is_set():
                    self._wake.set()
                else:
                    await self._on_signed_out()
            if self._gateway.signed_in.is_set():
                self._told.discard("signed_out")
            await asyncio.sleep(5)

    async def _on_signed_out(self) -> None:
        for worker in self._workers.values():
            worker.fall_behind()
        await self._tell_once(
            "critical",
            "signed_out",
            "Коллектор не вошёл в аккаунт Telegram. Войдите: /login или hdctl telegram login.",
        )

    async def _on_flood(self, seconds: int) -> None:
        await self._bus.alert(
            "warning",
            "flood_wait",
            f"Telegram просит подождать {seconds // 60} мин. Сбор продолжится сам.",
            {"seconds": seconds},
        )

    # The list of chats

    def _cached_chats(self) -> list[ChatEntry]:
        try:
            return _CHATS.validate_json((self._settings.state_dir / "chats.json").read_bytes())
        except (OSError, ValueError):
            return []

    async def _list_loop(self) -> None:
        while True:
            self._reload.clear()
            try:
                entries = _CHATS.validate_python(await self._control.call("GET", "/v1/chats") or [])
            except (ApiError, ValueError) as error:
                log.warning("the list of chats is not known", extra={"code": type(error).__name__})
            else:
                if self._apply_chats(entries):
                    atomic_write(
                        self._settings.state_dir / "chats.json", _CHATS.dump_json(entries, indent=2)
                    )
            try:
                await asyncio.wait_for(self._reload.wait(), LIST_SECONDS)
            except TimeoutError:
                continue

    def _apply_chats(self, entries: list[ChatEntry]) -> bool:
        """False when nothing changed."""
        if entries == [worker.entry for worker in self._workers.values()]:
            return False
        before, self._workers = self._workers, {}
        for entry in entries:
            worker = before.get(entry.ref)
            if worker is None:
                worker = ChatWorker(
                    entry,
                    self._root,
                    self._gateway,
                    self._queue,
                    self._rule,
                    self._settings.archive_part_mb * 1024 * 1024,
                )
            elif entry.enabled and not worker.entry.enabled:
                worker.fall_behind()
                worker.retry_at = 0
            worker.entry = entry
            self._workers[entry.ref] = worker
        self._wake.set()
        return True

    def _worker_of(self, chat_id: int | None) -> ChatWorker | None:
        for worker in self._workers.values():
            if worker.info and worker.info.chat_id == chat_id and worker.entry.enabled:
                return worker
        return None

    # Messages

    async def _sync_loop(self) -> None:
        """Opens the chats and catches up, one after another. A public chat may send no updates."""
        while True:
            self._wake.clear()
            for worker in list(self._workers.values()):
                if not self._active:
                    break
                now = time.monotonic()
                # A chat in trouble must not make the healthy ones ask Telegram more often.
                due = not worker.live or now >= worker.synced_at + SYNC_SECONDS
                if worker.entry.enabled and due and now >= worker.retry_at:
                    await self._guard(worker, lambda worker=worker: self._sync(worker))
            try:
                await asyncio.wait_for(self._wake.wait(), PASS_SECONDS)
            except TimeoutError:
                continue

    async def _sync(self, worker: ChatWorker) -> None:
        if worker.archive is None:
            info = await worker.resolve()
            if any(
                other is not worker and other.archive and other.info.chat_id == info.chat_id
                for other in self._workers.values()
                if other.info
            ):
                worker.info = None
                raise AccessError("duplicate")
            await worker.open()
        await worker.catch_up()
        worker.synced_at = time.monotonic()

    def _on_update(self, kind: str, event: Any) -> None:
        """Called for every chat of the account; only the chats of the list are looked at."""
        if self._paused:
            return
        worker = self._worker_of(event.chat_id)
        if kind == "delete" and event.chat_id is None:
            record = delete_record(None, sorted(event.deleted_ids), "event", utc_now())
            note_unrouted(self._root / UNROUTED_FILE, record)
        elif worker is None:
            return
        elif kind == "new":
            worker.on_new(event.message)
        elif kind == "edit":
            worker.on_edit(event.message)
        else:
            worker.on_delete(event.deleted_ids)

    async def _flush_loop(self) -> None:
        while True:
            await asyncio.sleep(FLUSH_SECONDS)
            for worker in list(self._workers.values()):
                if worker.live:
                    await self._guard(worker, worker.flush)

    async def _history_loop(self) -> None:
        """The chats take turns, a step each."""
        while True:
            waiting = [
                worker
                for worker in self._workers.values()
                if worker.has_history and time.monotonic() >= worker.retry_at
            ]
            for worker in waiting:
                if self._active and worker.has_history:
                    await self._guard(worker, worker.read_history)
            await asyncio.sleep(1 if waiting and self._active else 10)

    async def _recheck_loop(self) -> None:
        """Every day after the hour of the settings, and when a command asks for it."""
        while True:
            try:
                chat_id, days = await asyncio.wait_for(self._rechecks.get(), RECHECK_CHECK_SECONDS)
                chosen = [worker] if (worker := self._worker_of(chat_id)) else []
            except TimeoutError:
                chosen, days = self._recheck_due(), self._settings.recheck_days
            for worker in chosen:
                if self._active and worker.live:
                    await self._guard(worker, lambda worker=worker, days=days: worker.recheck(days))

    def _recheck_due(self) -> list[ChatWorker]:
        """The chats not rechecked since that hour last came. The server may have slept then."""
        now = datetime.now(ZoneInfo(self._settings.timezone))
        hour = now.replace(hour=self._settings.recheck_hour, minute=0, second=0, microsecond=0)
        if hour > now:
            hour -= timedelta(days=1)
        due = []
        for worker in self._workers.values():
            if worker.archive and worker.live:
                state = worker.archive.state
                last = state.last_recheck_at or state.backfill.started_at or ""
                if last < utc_text(hour):
                    due.append(worker)
        return due

    # Media

    async def _media_loop(self) -> None:
        while True:
            if not self._active or not await self._enough_room():
                await asyncio.sleep(30)
                continue
            live = [worker for worker in self._workers.values() if worker.live]
            chats = [worker.info.chat_id for worker in live if worker.info]
            item = self._queue.next(chats)
            self._runtime.details["media_waiting"] = len(self._queue)
            worker = self._worker_of(item.chat_id) if item else None
            if item is None or worker is None:
                await asyncio.sleep(5)
                continue
            await self._guard(worker, lambda item=item, worker=worker: self._download(worker, item))

    async def _enough_room(self) -> bool:
        self._root.mkdir(parents=True, exist_ok=True)
        if shutil.disk_usage(self._root).free >= self._settings.media_min_free_gb * 1024**3:
            self._told.discard("disk_low")
            return True
        await self._tell_once(
            "critical", "disk_low", "На диске мало места: файлы из чатов пока не скачиваются."
        )
        return False

    async def _download(self, worker: ChatWorker, item: MediaItem) -> None:
        info, archive = worker.info, worker.archive
        if info is None or archive is None:
            return
        try:
            message = await self._gateway.message(info, item.msg_id)
            media = getattr(message, "file", None)
            if media is None:
                # The message or its file is gone.
                self._queue.done(item)
                return
            name = media_name(item.month, item.msg_id, media.ext)
            target = archive.folder / name
            if not target.exists():
                target.parent.mkdir(parents=True, exist_ok=True)
                temporary = temporary_path(target)
                try:
                    if not await self._gateway.download(message, temporary):
                        self._queue.done(item)
                        return
                    await in_thread(replace, temporary, target)
                finally:
                    temporary.unlink(missing_ok=True)
            await worker.save_media(item.msg_id, name)
        except (AccessError, SignedOut, ConnectionError):
            raise
        except Exception as error:
            again = self._queue.failed(item)
            log.warning(
                "file not downloaded",
                extra={
                    "chat_id": item.chat_id,
                    "msg_id": item.msg_id,
                    "code": type(error).__name__,
                    "again": again,
                },
            )
            return
        self._queue.done(item)

    # Status and commands

    async def _status_loop(self) -> None:
        last, sent_at = "", 0.0
        while True:
            status = {
                "account": "signed_in" if self._gateway.signed_in.is_set() else "signed_out",
                "paused": self._paused,
                "chats": [worker.status(self._paused) for worker in self._workers.values()],
            }
            text = json.dumps(status)
            if text != last or time.monotonic() - sent_at >= STATUS_SECONDS:
                await self._bus.publish_plain("evt.collector.status", status)
                last, sent_at = text, time.monotonic()
            await asyncio.sleep(1)

    async def _on_command(self, subject: str, body: dict[str, Any]) -> dict[str, Any]:
        command = subject.removeprefix("ctl.collector.")
        try:
            data = await self._command(command, body)
        except (KeyError, TypeError, ValueError):
            return {"ok": False, "error": "bad_request", "data": None}
        except (ConnectionError, TimeoutError):
            return {"ok": False, "error": "not_connected", "data": None}
        except SignedOut:
            return {"ok": False, "error": "signed_out", "data": None}
        if data is False:
            return {"ok": False, "error": "unknown_command", "data": None}
        log.info("command done", extra={"command": command})
        return {"ok": True, "error": "", "data": data}

    async def _command(self, command: str, body: dict[str, Any]) -> Any:
        """The answer of the command, or False for an unknown one."""
        match command:
            case "reload":
                self._reload.set()
            case "pause":
                self._paused = True
                self._paused_file.touch()
            case "resume":
                self._paused = False
                self._paused_file.unlink(missing_ok=True)
                for worker in self._workers.values():
                    worker.fall_behind()
                self._wake.set()
            case "recheck":
                days = int(body.get("days") or self._settings.recheck_days)
                self._rechecks.put_nowait((int(body["chat_id"]), max(1, days)))
            case "dialogs":
                if not self._gateway.signed_in.is_set():
                    raise SignedOut
                return [
                    {
                        "chat_id": chat.chat_id,
                        "title": chat.title,
                        "username": chat.username or "",
                        "kind": chat.kind,
                    }
                    for chat in await self._gateway.dialogs()
                ]
            case "login.start":
                return self._login_answer(await self._gateway.login_start(str(body["phone"])))
            case "login.code":
                return self._login_answer(await self._gateway.login_code(str(body["code"])))
            case "login.password":
                password = str(body["password"])
                return self._login_answer(await self._gateway.login_password(password))
            case "logout":
                if not await self._gateway.logout():
                    raise ConnectionError
                self._told.add("signed_out")
            case _:
                return False
        return None

    def _login_answer(self, result: LoginResult) -> dict[str, Any]:
        if result.step == "signed_in":
            self._wake.set()
        return result._asdict()


async def main(runtime: Runtime, settings: CollectorSettings) -> None:
    try:
        lock = ArchiveLock(settings.archive_dir / LOCK_FILE)
    except ArchiveLocked:
        await runtime.bus.alert(
            "critical", "archive_locked", "Архив занят другой программой: коллектор не запущен."
        )
        raise
    token = settings.internal_token.get_secret_value()
    try:
        async with ApiClient(settings.control_api_url, token) as control:
            await Collector(runtime, settings, control).run()
    finally:
        lock.release()
