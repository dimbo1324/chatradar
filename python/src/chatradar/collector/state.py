"""state.json: what is known about the parts of one chat. Can be rebuilt from the parts."""

import json
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Any, Self

from chatradar.collector.files import atomic_write
from chatradar.collector.layout import STATE_FILE, parse_part_key
from chatradar.collector.records import Record, escape_line_breaks, normal_date
from chatradar.common.events import utc_now


class StateUnreadable(Exception):
    """The file is there but cannot be read right now, so nothing may be changed."""


@dataclass
class Chunk:
    """One part. The ids are those of its messages, the count is of all its records."""

    records: int = 0
    first_id: int = 0
    last_id: int = 0
    bytes: int = 0

    def count(self, record: Record) -> None:
        self.records += 1
        if record["kind"] == "message":
            msg_id = record["msg_id"]
            self.first_id = min(self.first_id or msg_id, msg_id)
            self.last_id = max(self.last_id, msg_id)


@dataclass
class Backfill:
    done: bool = False
    head_id: int = 0
    # Everything from here up to head_id is in the archive.
    oldest_done_id: int = 0
    started_at: str | None = None


@dataclass
class ChatState:
    chat_id: int
    title: str = ""
    username: str | None = None
    phase: str = "head_backfill"
    last_id: int = 0
    floor_id: int = 0
    floor_reason: str | None = None
    last_recheck_at: str | None = None
    newest_date: str | None = None
    backfill: Backfill = field(default_factory=Backfill)
    chunks: dict[str, Chunk] = field(default_factory=dict)
    updated_at: str = ""

    def see_date(self, date: str) -> None:
        self.newest_date = max(self.newest_date or date, date)

    def to_bytes(self) -> bytes:
        body: dict[str, Any] = {"v": 1} | asdict(self)
        body["chunks"] = dict(sorted(body["chunks"].items()))
        text = json.dumps(body, ensure_ascii=False, indent=2)
        return escape_line_breaks(text).encode("utf-8", errors="replace") + b"\n"

    @classmethod
    def from_bytes(cls, data: bytes) -> Self:
        """Raises ValueError, TypeError or KeyError when the file is damaged."""
        body = json.loads(data.removeprefix(b"\xef\xbb\xbf"))
        if not isinstance(body, dict):
            raise ValueError("not an object")
        backfill = body.get("backfill") or {}
        chunks = {}
        for key, value in (body.get("chunks") or {}).items():
            chunk = Chunk(**{name: int(value[name]) for name in Chunk.__dataclass_fields__})
            # A key such as ../x must never become a path.
            if parse_part_key(key):
                chunks[key] = chunk
        return cls(
            chat_id=int(body["chat_id"]),
            title=str(body.get("title") or ""),
            username=body.get("username") or None,
            phase=str(body["phase"]),
            last_id=int(body.get("last_id", 0)),
            floor_id=int(body.get("floor_id", 0)),
            floor_reason=body.get("floor_reason") or None,
            last_recheck_at=_date(body.get("last_recheck_at")),
            newest_date=_date(body.get("newest_date")),
            backfill=Backfill(
                done=bool(backfill.get("done")),
                head_id=int(backfill.get("head_id", 0)),
                oldest_done_id=int(backfill.get("oldest_done_id", 0)),
                started_at=_date(backfill.get("started_at")),
            ),
            chunks=chunks,
            updated_at=normal_date(body["updated_at"]),
        )


def _date(value: str | None) -> str | None:
    return normal_date(value) if value else None


def load_state(folder: Path) -> ChatState | None:
    """None when the file is missing or damaged; StateUnreadable when it cannot be read now."""
    try:
        data = (folder / STATE_FILE).read_bytes()
    except (FileNotFoundError, NotADirectoryError):
        return None
    except OSError as error:
        raise StateUnreadable from error
    try:
        return ChatState.from_bytes(data)
    except (ValueError, TypeError, KeyError, AttributeError):
        return None


def save_state(folder: Path, state: ChatState) -> None:
    state.updated_at = utc_now()
    atomic_write(folder / STATE_FILE, state.to_bytes())
