"""What the handlers share."""

import secrets
from dataclasses import dataclass, field
from zoneinfo import ZoneInfo

from chatradar.bot.confirm import Confirmations
from chatradar.common.http import ApiClient

_KEPT = 200


class Searches:
    """The latest searches: a button is too small to carry the words."""

    def __init__(self) -> None:
        self._kept: dict[str, tuple[str, str]] = {}

    def add(self, query: str, period: str) -> str:
        if len(self._kept) >= _KEPT:
            del self._kept[next(iter(self._kept))]
        token = secrets.token_hex(6)
        self._kept[token] = (query, period)
        return token

    def get(self, token: str) -> tuple[str, str] | None:
        return self._kept.get(token)


@dataclass
class Desk:
    control: ApiClient
    agent: ApiClient
    zone: ZoneInfo
    confirmations: Confirmations = field(default_factory=Confirmations)
    searches: Searches = field(default_factory=Searches)
