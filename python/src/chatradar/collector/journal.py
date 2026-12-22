"""Replacing the parts of a month as one step.

New parts are prepared beside the old ones, then a journal says that the rewrite is decided, and
only then the parts move into place. After a crash a journal means: finish it.
"""

import json
from pathlib import Path

from chatradar.collector.files import atomic_write, remove, replace
from chatradar.collector.layout import (
    MAX_PART,
    list_parts,
    parse_part_key,
    part_key,
    part_path,
)

_JOURNAL = ".commit.json"
_STAGED = ".jsonl.new"


def _staged_path(folder: Path, key: str) -> Path:
    return folder / f".{key}{_STAGED}"


def _journal_path(folder: Path, month: str) -> Path:
    return folder / f".{month}{_JOURNAL}"


def commit_month(folder: Path, month: str, payloads: list[bytes]) -> None:
    """Makes the payloads the parts 001 to N of the month and deletes the others."""
    if len(payloads) > MAX_PART:
        raise ValueError("a month cannot have so many parts")
    first = part_key(month, 1)
    if len(payloads) == 1 and all(key == first for key in list_parts(folder, month)):
        atomic_write(part_path(folder, first), payloads[0])
        return
    staged = [_staged_path(folder, part_key(month, n)) for n in range(1, len(payloads) + 1)]
    journal = _journal_path(folder, month)
    try:
        for path, payload in zip(staged, payloads, strict=True):
            atomic_write(path, payload)
        atomic_write(journal, json.dumps({"month": month, "parts": len(payloads)}).encode())
    except OSError:
        # When the journal cannot be removed, the prepared parts must stay for the recovery.
        remove(journal)
        for path in staged:
            path.unlink(missing_ok=True)
        raise
    _finish(folder, month, len(payloads))


def _finish(folder: Path, month: str, count: int) -> None:
    """Can be repeated after a crash at any point."""
    for number in range(1, count + 1):
        key = part_key(month, number)
        staged = _staged_path(folder, key)
        if staged.exists():
            replace(staged, part_path(folder, key))
    for key in list_parts(folder, month):
        parsed = parse_part_key(key)
        if parsed and parsed[1] > count:
            remove(part_path(folder, key))
    remove(_journal_path(folder, month))


def _read_journal(path: Path) -> tuple[str, int] | None:
    data = path.read_bytes()
    try:
        body = json.loads(data)
        month, count = body["month"], body["parts"]
        valid = parse_part_key(part_key(month, count)) == (month, count)
    except (ValueError, TypeError, KeyError):
        return None
    return (month, count) if valid else None


def finish_commits(folder: Path) -> set[str]:
    """Finishes interrupted rewrites, drops parts prepared for no journal. Returns the months."""
    finished = set()
    for journal in folder.glob(f".*{_JOURNAL}"):
        if decided := _read_journal(journal):
            _finish(folder, *decided)
            finished.add(decided[0])
        else:
            remove(journal)
    for staged in folder.glob(f".*{_STAGED}"):
        remove(staged)
    return finished
