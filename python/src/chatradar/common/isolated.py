"""Parsing foreign files in a process of its own, which can be killed when it hangs."""

import asyncio
import multiprocessing
import sys
from collections.abc import Callable
from multiprocessing.connection import Connection
from typing import Any

MEMORY_LIMIT = 2 * 1024**3


class ParseError(Exception):
    """The file cannot be read; the code is a short fixed word."""

    def __init__(self, code: str) -> None:
        super().__init__(code)
        self.code = code


def _child(sender: Connection, function: Callable[..., Any], arguments: tuple[Any, ...]) -> None:
    if sys.platform != "win32":
        import resource

        resource.setrlimit(resource.RLIMIT_AS, (MEMORY_LIMIT, MEMORY_LIMIT))
    try:
        sender.send((True, function(*arguments)))
    except ParseError as error:
        sender.send((False, error.code))
    except BaseException:
        sender.send((False, "unreadable"))


def _run(function: Callable[..., Any], arguments: tuple[Any, ...], timeout: float) -> Any:
    context = multiprocessing.get_context("spawn")
    receiver, sender = context.Pipe(duplex=False)
    process = context.Process(target=_child, args=(sender, function, arguments), daemon=True)
    process.start()
    # Only the child writes: when it dies, reading ends instead of waiting.
    sender.close()
    try:
        if not receiver.poll(timeout):
            raise ParseError("timeout")
        done, value = receiver.recv()
    except (EOFError, OSError) as error:
        raise ParseError("unreadable") from error
    finally:
        process.kill()
        process.join()
        receiver.close()
    if not done:
        raise ParseError(value)
    return value


async def run_isolated(function: Callable[..., Any], *arguments: Any, timeout: float) -> Any:
    """Calls a function of a module (not a lambda) with simple arguments. Raises ParseError."""
    return await asyncio.to_thread(_run, function, arguments, timeout)
