"""One chat of the archive: opening with recovery, appending, merging older messages.

The functions block, so the caller runs them in a thread, one at a time for a chat.
"""

import json
import os
from collections.abc import Iterable
from dataclasses import replace as copy_of
from itertools import groupby
from pathlib import Path
from typing import NamedTuple, Self

from chatradar.collector import files
from chatradar.collector.journal import commit_month, finish_commits
from chatradar.collector.layout import (
    MEDIA_DIR,
    chat_folder_name,
    chat_folders,
    list_parts,
    parse_part_key,
    part_key,
    part_path,
)
from chatradar.collector.records import (
    Line,
    Record,
    encode_line,
    event_month,
    normal_date,
    read_lines,
    sort_id,
)
from chatradar.collector.state import ChatState, Chunk, StateUnreadable, load_state, save_state

_TAIL = 64 * 1024
_UNROUTED_LIMIT = 2 * 1024 * 1024
_UNROUTED_KEEP = 1024 * 1024


class ArchiveError(Exception):
    """The files are not what the state says; opening the chat again repairs it."""


class Known(NamedTuple):
    """What the archive holds of a message now."""

    date: str
    text: str
    edit_date: str
    deleted: bool


def find_folder(root: Path, chat_id: int) -> Path | None:
    """By the id in state.json; a folder without a readable state counts by its name."""
    fallback = None
    for folder in chat_folders(root):
        try:
            state = load_state(folder)
        except StateUnreadable:
            state = None
        if state is None:
            if fallback is None and folder.name.endswith(f"_{chat_id}"):
                fallback = folder
        elif state.chat_id == chat_id:
            return folder
    return fallback


# Recovery


def _scan(path: Path) -> Chunk:
    chunk = Chunk(bytes=path.stat().st_size)
    for line in read_lines(path):
        if line.record:
            chunk.count(line.record)
    return chunk


def _repair_tail(path: Path) -> None:
    """Cuts a damaged last line, ends a whole one. Reads only the end of the file."""
    size = path.stat().st_size
    if size == 0:
        return
    window = _TAIL
    with path.open("rb") as file:
        while True:
            start = max(0, size - window)
            file.seek(start)
            data = file.read()
            body = data.removesuffix(b"\n")
            if start == 0 or b"\n" in body:
                break
            window *= 2
    cut = body.rfind(b"\n") + 1
    last = body[cut:].strip()
    # A whole line of an unknown kind is kept, so it only has to be an object.
    if last and not _is_object(last):
        os.truncate(path, start + cut)
    elif not data.endswith(b"\n"):
        files.append(path, b"\n")


def _is_object(data: bytes) -> bool:
    try:
        return isinstance(json.loads(data), dict)
    except (ValueError, RecursionError):
        return False


def _rebuilt(folder: Path, parts: list[str], chat_id: int, title: str) -> ChatState:
    state = ChatState(chat_id=chat_id, title=title, phase="recover")
    for key in reversed(parts):
        for line in read_lines(part_path(folder, key)):
            if line.record and line.record["kind"] == "message":
                state.see_date(line.record["date"])
        if state.newest_date:
            break
    return state


def recover(folder: Path, chat_id: int, title: str) -> ChatState:
    """Brings state.json in line with the parts, which are the truth."""
    saved = load_state(folder)
    for leftover in (*folder.glob(".*.tmp"), *folder.glob(f"{MEDIA_DIR}/*/.*.tmp")):
        files.remove(leftover)
    rewritten = finish_commits(folder)
    parts = list_parts(folder)
    known = saved.chunks if saved else {}
    chunks: dict[str, Chunk] = {}
    for key in parts:
        path = part_path(folder, key)
        chunk = known.get(key)
        if chunk and key[:7] not in rewritten and chunk.bytes == path.stat().st_size:
            chunks[key] = chunk
        else:
            _repair_tail(path)
            chunks[key] = _scan(path)
    oldest = min((chunk.first_id for chunk in chunks.values() if chunk.first_id), default=0)
    newest = max((chunk.last_id for chunk in chunks.values()), default=0)
    state = saved or _rebuilt(folder, parts, chat_id, title)
    if saved is None:
        # What was before the oldest message is unknown: perhaps it was deleted on purpose.
        state.floor_id = oldest
    elif any(key not in chunks and key[:7] not in rewritten for key in known):
        state.floor_id = max(state.floor_id, oldest or state.last_id)
        state.floor_reason = "manual_delete"
    state.last_id = max(state.last_id, newest)
    state.chunks = chunks
    save_state(folder, state)
    return state


# Merging


def _edited(record: Record) -> str:
    try:
        return normal_date(record["edit_date"])
    except (KeyError, TypeError, ValueError):
        return ""


def fresh_messages(messages: Iterable[Record], known: set[int]) -> list[Record]:
    """The messages not known yet, by id, each one once."""
    by_id: dict[int, Record] = {}
    for message in messages:
        if message["msg_id"] not in known:
            by_id.setdefault(message["msg_id"], message)
    return [by_id[key] for key in sorted(by_id)]


def in_order(lines: Iterable[Line]) -> list[Line]:
    """By message, a message before the other records of its id. A line nobody understands stays
    after the line it followed."""
    keyed = []
    place = (0, 0)
    for line in lines:
        if line.record:
            place = (sort_id(line.record), int(line.record["kind"] != "message"))
        keyed.append((place, line))
    return [line for _, line in sorted(keyed, key=lambda item: item[0])]


def split_parts(lines: Iterable[Line], limit: int) -> list[list[Line]]:
    """A part closes with the line that reached the limit."""
    groups: list[list[Line]] = [[]]
    size = 0
    for line in lines:
        if size >= limit:
            groups.append([])
            size = 0
        groups[-1].append(line)
        size += len(line.data)
    return groups


class ChatArchive:
    def __init__(self, folder: Path, state: ChatState, part_bytes: int) -> None:
        self.folder = folder
        self.state = state
        self._limit = part_bytes

    @classmethod
    def open(
        cls, root: Path, chat_id: int, title: str, username: str | None, part_bytes: int
    ) -> Self:
        folder = find_folder(root, chat_id)
        if folder is None:
            folder = root / chat_folder_name(title, chat_id)
            state = ChatState(chat_id=chat_id)
        else:
            state = recover(folder, chat_id, title)
        state.title, state.username = title, username
        save_state(folder, state)
        return cls(folder, state, part_bytes)

    def save(self) -> None:
        save_state(self.folder, self.state)

    def append(self, records: list[Record]) -> None:
        """The live way: to the last part of the month."""
        if not records:
            return
        ordered = sorted(records, key=lambda record: (event_month(record), sort_id(record)))
        batches = [
            (self._append_key(month), list(group))
            for month, group in groupby(ordered, key=event_month)
        ]
        for key, batch in batches:
            path = part_path(self.folder, key)
            if key in self.state.chunks:
                chunk = copy_of(self.state.chunks[key])
            else:
                chunk = _scan(path) if path.exists() else Chunk()
            files.append(path, b"".join(encode_line(record) for record in batch))
            for record in batch:
                chunk.count(record)
                if record["kind"] == "message":
                    self.state.last_id = max(self.state.last_id, record["msg_id"])
                    self.state.see_date(record["date"])
            chunk.bytes = path.stat().st_size
            self.state.chunks[key] = chunk
        self.save()

    def _append_key(self, month: str) -> str:
        listed = [key for key in self.state.chunks if key.startswith(month)]
        present = list_parts(self.folder, month)
        if not set(listed) <= set(present):
            raise ArchiveError("a part is missing")
        if not present:
            return part_key(month, 1)
        last = present[-1]
        if part_path(self.folder, last).stat().st_size < self._limit:
            return last
        parsed = parse_part_key(last)
        return part_key(month, parsed[1] + 1 if parsed else 1)

    def merge(self, messages: list[Record]) -> None:
        """Puts older messages where they belong; what is in the archive already is not touched."""
        ordered = sorted(messages, key=event_month)
        for month, group in groupby(ordered, key=event_month):
            self._merge_month(month, list(group))

    def _merge_month(self, month: str, messages: list[Record]) -> None:
        lines = [
            line
            for key in list_parts(self.folder, month)
            for line in read_lines(part_path(self.folder, key))
        ]
        known = {
            line.record["msg_id"]
            for line in lines
            if line.record and line.record["kind"] == "message"
        }
        fresh = fresh_messages(messages, known)
        if not fresh:
            return
        lines += [Line(encode_line(message), message) for message in fresh]
        groups = split_parts(in_order(lines), self._limit)
        payloads = [b"".join(line.data for line in group) for group in groups]
        commit_month(self.folder, month, payloads)
        chunks = {key: chunk for key, chunk in self.state.chunks.items() if key[:7] != month}
        for number, (group, payload) in enumerate(zip(groups, payloads, strict=True), 1):
            chunk = Chunk(bytes=len(payload))
            for line in group:
                if line.record:
                    chunk.count(line.record)
            chunks[part_key(month, number)] = chunk
        self.state.chunks = chunks
        for message in fresh:
            self.state.see_date(message["date"])
        self.save()

    def merge_history(self, messages: list[Record], oldest_id: int, done: bool) -> None:
        """A step of the walk into the past; its progress is saved after the messages."""
        self.merge(messages)
        self.state.backfill.oldest_done_id = oldest_id
        self.state.backfill.done = done
        self.save()

    def known_since(self, date: str) -> dict[int, Known]:
        """The messages sent since the date, with their edits and deletions applied."""
        found: dict[int, Known] = {}
        changes: list[Record] = []
        for key in list_parts(self.folder):
            if key[:7] < date[:7]:
                continue
            for line in read_lines(part_path(self.folder, key)):
                record = line.record
                if record and record["kind"] != "message":
                    changes.append(record)
                elif record and record["date"] >= date:
                    found[record["msg_id"]] = Known(
                        record["date"],
                        record.get("text") or "",
                        _edited(record),
                        False,
                    )
        for record in changes:
            if record["kind"] == "delete":
                for msg_id in record["msg_ids"]:
                    if msg_id in found:
                        found[msg_id] = found[msg_id]._replace(deleted=True)
            elif record["kind"] == "edit" and record["msg_id"] in found:
                edited = _edited(record)
                before = found[record["msg_id"]]
                if edited >= before.edit_date:
                    found[record["msg_id"]] = before._replace(
                        text=record.get("text") or "", edit_date=edited
                    )
        return found


def note_unrouted(path: Path, record: Record) -> None:
    """Deletions that Telegram announced without naming the chat."""
    files.append(path, encode_line(record))
    if path.stat().st_size > _UNROUTED_LIMIT:
        data = path.read_bytes()[-_UNROUTED_KEEP:]
        files.atomic_write(path, data[data.find(b"\n") + 1 :])
