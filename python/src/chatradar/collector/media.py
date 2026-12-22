"""Which media are downloaded, and the queue of those that still wait."""

import re
import sqlite3
import time
from collections.abc import Collection, Iterable
from pathlib import Path
from typing import NamedTuple

from chatradar.collector.layout import MEDIA_DIR
from chatradar.collector.records import Record, event_month

MAX_ATTEMPTS = 5
_EXTENSION = re.compile(r"\.[a-z0-9]{1,8}")


class MediaRule(NamedTuple):
    types: frozenset[str]
    max_bytes: int

    def accepts(self, record: Record) -> bool:
        media = record["media"]
        return (
            media is not None
            and media["type"] in self.types
            and (media["size"] or 0) <= self.max_bytes
            and record["service"] is None
        )


class MediaItem(NamedTuple):
    chat_id: int
    msg_id: int
    month: str
    attempts: int


def media_name(month: str, msg_id: int, extension: str | None) -> str:
    """The path relative to the folder of the chat."""
    suffix = (extension or "").lower()
    if not _EXTENSION.fullmatch(suffix):
        suffix = ".bin"
    return f"{MEDIA_DIR}/{month}/{msg_id}{suffix}"


class MediaQueue:
    """A small SQLite file: a restart must not forget what was not downloaded yet."""

    def __init__(self, path: Path) -> None:
        path.parent.mkdir(parents=True, exist_ok=True)
        self._db = sqlite3.connect(path)
        self._db.execute(
            """CREATE TABLE IF NOT EXISTS media (
                chat_id INTEGER NOT NULL,
                msg_id INTEGER NOT NULL,
                month TEXT NOT NULL,
                attempts INTEGER NOT NULL DEFAULT 0,
                not_before REAL NOT NULL DEFAULT 0,
                PRIMARY KEY (chat_id, msg_id))"""
        )

    def close(self) -> None:
        self._db.close()

    def __len__(self) -> int:
        return self._db.execute("SELECT count(*) FROM media").fetchone()[0]

    def add(self, records: Iterable[Record], rule: MediaRule) -> None:
        rows = [
            (record["chat_id"], record["msg_id"], event_month(record))
            for record in records
            if rule.accepts(record)
        ]
        with self._db:
            self._db.executemany(
                "INSERT OR IGNORE INTO media (chat_id, msg_id, month) VALUES (?, ?, ?)", rows
            )

    def next(self, chats: Collection[int]) -> MediaItem | None:
        """The newest medium of these chats that may be tried now."""
        marks = ",".join("?" * len(chats))
        row = self._db.execute(
            f"""SELECT chat_id, msg_id, month, attempts FROM media
                WHERE not_before <= ? AND chat_id IN ({marks})
                ORDER BY month DESC, msg_id DESC LIMIT 1""",
            (time.time(), *chats),
        ).fetchone()
        return MediaItem(*row) if row else None

    def done(self, item: MediaItem) -> None:
        with self._db:
            self._db.execute(
                "DELETE FROM media WHERE chat_id = ? AND msg_id = ?", (item.chat_id, item.msg_id)
            )

    def failed(self, item: MediaItem) -> bool:
        """Puts it off; False when that was the last attempt."""
        if item.attempts + 1 >= MAX_ATTEMPTS:
            self.done(item)
            return False
        with self._db:
            self._db.execute(
                """UPDATE media SET attempts = attempts + 1, not_before = ?
                   WHERE chat_id = ? AND msg_id = ?""",
                (time.time() + 60 * 4**item.attempts, item.chat_id, item.msg_id),
            )
        return True
