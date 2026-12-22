import json
import logging
import sys

from chatradar.common.logs import JsonFormatter


def record(name: str, message: str, *args: object, error: bool = False) -> logging.LogRecord:
    info = sys.exc_info() if error else None
    return logging.LogRecord(name, logging.ERROR, "file.py", 1, message, args, info)


def test_exception_text_is_not_logged() -> None:
    try:
        raise ValueError("private text")
    except ValueError:
        line = JsonFormatter("test").format(record("chatradar.x", "failed", error=True))
    assert "private text" not in line
    assert json.loads(line)["error"][0]["type"] == "ValueError"


def test_arguments_of_a_library_are_not_logged() -> None:
    line = JsonFormatter("test").format(record("library", "cannot open %s", "private text"))
    assert "private text" not in line
    assert json.loads(line)["msg"] == "cannot open %s"
