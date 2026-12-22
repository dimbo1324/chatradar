"""Writing that survives a crash, and the lock of the one writer."""

import os
import secrets
import sys
import time
from collections.abc import Callable
from pathlib import Path
from typing import IO

LOCK_RETRIES = (0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 0.8, 0.8, 0.8)


class ArchiveLocked(Exception):
    """Another process writes to this archive."""


def _patiently(operation: Callable[[], object]) -> None:
    """On Windows a file that somebody reads cannot be replaced for a moment."""
    for delay in LOCK_RETRIES:
        try:
            operation()
            return
        except PermissionError:
            time.sleep(delay)
    operation()


def _sync_folder(folder: Path) -> None:
    if sys.platform == "win32":
        return
    descriptor = os.open(folder, os.O_RDONLY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def replace(source: Path, target: Path) -> None:
    _patiently(lambda: source.replace(target))
    _sync_folder(target.parent)


def remove(path: Path) -> None:
    _patiently(lambda: path.unlink(missing_ok=True))


def temporary_path(path: Path) -> Path:
    return path.with_name(f".{path.name}.{secrets.token_hex(4)}.tmp")


def atomic_write(path: Path, data: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = temporary_path(path)
    try:
        with temporary.open("xb") as file:
            file.write(data)
            file.flush()
            os.fsync(file.fileno())
        replace(temporary, path)
    except BaseException:
        temporary.unlink(missing_ok=True)
        raise


def append(path: Path, data: bytes) -> None:
    """All of the data or, when the disk is full, nothing."""
    created = not path.exists()
    with path.open("ab", buffering=0) as file:
        size = file.seek(0, os.SEEK_END)
        rest = memoryview(data)
        try:
            while rest:
                rest = rest[file.write(rest) :]
            os.fsync(file.fileno())
        except OSError:
            file.truncate(size)
            raise
    if created:
        _sync_folder(path.parent)


class ArchiveLock:
    """Held while the process lives: the system lets it go when the process ends in any way."""

    def __init__(self, path: Path) -> None:
        path.parent.mkdir(parents=True, exist_ok=True)
        self._file: IO[bytes] = path.open("a+b")
        try:
            self._lock()
        except OSError as error:
            self._file.close()
            raise ArchiveLocked from error

    def _lock(self) -> None:
        if sys.platform == "win32":
            import msvcrt

            self._file.seek(0)
            msvcrt.locking(self._file.fileno(), msvcrt.LK_NBLCK, 1)
        else:
            import fcntl

            fcntl.flock(self._file, fcntl.LOCK_EX | fcntl.LOCK_NB)

    def release(self) -> None:
        self._file.close()
