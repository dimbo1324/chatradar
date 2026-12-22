"""One JSON object per line on stdout.

Texts of messages, names and links must not reach the logs, and an exception easily carries them. So
of an exception only its type and place are written, and of a line of a foreign library only its
template, never the filled-in arguments.
"""

import json
import logging
import sys
import traceback
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

ROOT = "chatradar"
_STANDARD = set(vars(logging.makeLogRecord({}))) | {"message", "asctime", "taskName"}
_FRAMES = 6


def describe_error(error: BaseException) -> list[dict[str, Any]]:
    """Type and place of an exception; a group gives one entry for each of its members."""
    if isinstance(error, BaseExceptionGroup):
        return [entry for inner in error.exceptions for entry in describe_error(inner)]
    frames = traceback.extract_tb(error.__traceback__)[-_FRAMES:]
    places = [f"{Path(frame.filename).name}:{frame.lineno}:{frame.name}" for frame in frames]
    return [{"type": type(error).__name__, "at": places}]


class JsonFormatter(logging.Formatter):
    def __init__(self, service: str) -> None:
        super().__init__()
        self._service = service

    def format(self, record: logging.LogRecord) -> str:
        line: dict[str, Any] = {
            "ts": datetime.fromtimestamp(record.created, UTC).isoformat(timespec="milliseconds"),
            "level": record.levelname.lower(),
            "service": self._service,
        }
        if record.name.split(".")[0] == ROOT:
            line["msg"] = record.getMessage()
            line |= {key: value for key, value in vars(record).items() if key not in _STANDARD}
        else:
            line["msg"] = str(record.msg) if record.args else "message of a library"
            line["logger"] = record.name
            line["at"] = f"{record.module}:{record.lineno}"
        if record.exc_info and record.exc_info[1]:
            line["error"] = describe_error(record.exc_info[1])
        return json.dumps(line, ensure_ascii=False, default=str)


def setup_logging(service: str, level: str) -> None:
    handler = logging.StreamHandler(sys.stdout)
    handler.setFormatter(JsonFormatter(service))
    root = logging.getLogger()
    root.handlers[:] = [handler]
    root.setLevel(logging.WARNING)
    known = logging.getLevelNamesMapping().get(level.upper(), logging.INFO)
    logging.getLogger(ROOT).setLevel(known)
