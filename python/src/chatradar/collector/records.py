"""The lines of the archive: docs/telegram-archive-format.md.

A record is a dict whose keys are already in the order of the format.
"""

import json
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, NamedTuple

Record = dict[str, Any]

# Some readers take these for the end of a line.
_LINE_BREAKS = {"\u2028": "\\u2028", "\u2029": "\\u2029", "\u0085": "\\u0085"}


def escape_line_breaks(text: str) -> str:
    for character, escaped in _LINE_BREAKS.items():
        text = text.replace(character, escaped)
    return text


def encode_line(record: Record) -> bytes:
    text = json.dumps(record, ensure_ascii=False, separators=(",", ":"))
    return escape_line_breaks(text).encode("utf-8", errors="replace") + b"\n"


def message_record(
    *,
    chat_id: int,
    msg_id: int,
    date: str,
    fetched_at: str,
    text: str = "",
    edit_date: str | None = None,
    sender_id: int | None = None,
    reply_to: int | None = None,
    topic_id: int | None = None,
    grouped_id: int | None = None,
    forwarded: bool = False,
    service: str | None = None,
    link: str | None = None,
    media: Record | None = None,
    views: int | None = None,
    forwards: int | None = None,
    reactions: Record | None = None,
    urls: list[str] | None = None,
) -> Record:
    record: Record = {
        "v": 1,
        "kind": "message",
        "source": "telegram",
        "chat_id": chat_id,
        "msg_id": msg_id,
        "date": date,
        "edit_date": edit_date,
        "fetched_at": fetched_at,
        "sender_id": sender_id,
        # Names are never collected.
        "sender_name": None,
        "sender_username": None,
        "text": text,
        "reply_to_msg_id": reply_to,
        "topic_id": topic_id,
        "grouped_id": grouped_id,
        "forwarded": forwarded,
        "service": service,
        "link": link,
        "media": media,
    }
    # The optional keys are written only when there is something to say.
    if views is not None:
        record["views"] = views
    if forwards is not None:
        record["forwards"] = forwards
    if reactions:
        record["reactions"] = reactions
    if urls:
        record["urls"] = urls
    return record


def media_info(
    kind: str,
    *,
    mime: str | None = None,
    size: int | None = None,
    duration: int | None = None,
    width: int | None = None,
    height: int | None = None,
    file_name: str | None = None,
) -> Record:
    return {
        "type": kind,
        "mime": mime,
        "size": size,
        "duration": duration,
        "width": width,
        "height": height,
        "file_name": file_name,
        "file": None,
    }


def edit_record(
    chat_id: int,
    msg_id: int,
    edit_date: str,
    text: str,
    media: Record | None,
    detected_by: str,
    fetched_at: str,
) -> Record:
    return {
        "v": 1,
        "kind": "edit",
        "chat_id": chat_id,
        "msg_id": msg_id,
        "edit_date": edit_date,
        "text": text,
        "media": media,
        "detected_by": detected_by,
        "fetched_at": fetched_at,
    }


def delete_record(
    chat_id: int | None, msg_ids: list[int], detected_by: str, fetched_at: str
) -> Record:
    return {
        "v": 1,
        "kind": "delete",
        "chat_id": chat_id,
        "msg_ids": msg_ids,
        "detected_by": detected_by,
        "fetched_at": fetched_at,
    }


def media_saved_record(chat_id: int, msg_id: int, file: str, fetched_at: str) -> Record:
    return {
        "v": 1,
        "kind": "media_saved",
        "chat_id": chat_id,
        "msg_id": msg_id,
        "file": file,
        "fetched_at": fetched_at,
    }


def sort_id(record: Record) -> int:
    if record["kind"] == "delete":
        return max(record["msg_ids"], default=0)
    return record["msg_id"]


_DATE_KEYS = {"message": "date", "edit": "edit_date"}


def event_month(record: Record) -> str:
    """The month, in UTC, whose part holds the record. The dates of the record must end in Z."""
    return record[_DATE_KEYS.get(record["kind"], "fetched_at")][:7]


def normal_date(text: str) -> str:
    """Any ISO date as UTC with whole seconds and a Z. Raises ValueError."""
    if len(text) == 20 and text.endswith("Z"):
        return text
    moment = datetime.fromisoformat(text)
    if moment.tzinfo is None:
        moment = moment.replace(tzinfo=UTC)
    return moment.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")


class Line(NamedTuple):
    """A line as it lies on the disk. A rewritten month keeps the bytes as they are."""

    data: bytes
    record: Record | None


def _is_id(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def parse_record(data: bytes) -> Record | None:
    """None for a line this version does not understand."""
    try:
        record = json.loads(data)
    except (ValueError, RecursionError):
        return None
    if not isinstance(record, dict):
        return None
    kind = record.get("kind")
    if kind == "delete":
        ids = record.get("msg_ids")
        return record if isinstance(ids, list) and all(map(_is_id, ids)) else None
    if kind not in ("message", "edit", "media_saved") or not _is_id(record.get("msg_id")):
        return None
    if kind == "message":
        try:
            record["date"] = normal_date(record["date"])
        except (KeyError, TypeError, ValueError):
            return None
    return record


def read_lines(path: Path) -> list[Line]:
    lines = (line.strip() for line in path.read_bytes().split(b"\n"))
    return [Line(line + b"\n", parse_record(line)) for line in lines if line]
