"""Actions that wait for the second press of the owner."""

import secrets
import time
from collections.abc import Awaitable, Callable

SECONDS = 60

# Does the thing and returns what to tell the owner.
Action = Callable[[], Awaitable[str]]


class Confirmations:
    def __init__(self, clock: Callable[[], float] = time.monotonic) -> None:
        self._clock = clock
        # Token → until when, which question, action.
        self._waiting: dict[str, tuple[float, str, Action]] = {}

    def add(self, *actions: Action) -> list[str]:
        """A token for each of the choices of one question."""
        now = self._clock()
        self._waiting = {key: kept for key, kept in self._waiting.items() if kept[0] > now}
        question = secrets.token_hex(4)
        tokens = [secrets.token_hex(8) for _ in actions]
        for token, action in zip(tokens, actions, strict=True):
            self._waiting[token] = (now + SECONDS, question, action)
        return tokens

    def take(self, token: str) -> Action | None:
        """The action, once; None when it is too late. The other choices are over as well."""
        found = self._waiting.get(token)
        if not found or found[0] <= self._clock():
            return None
        self._waiting = {key: kept for key, kept in self._waiting.items() if kept[1] != found[1]}
        return found[2]
