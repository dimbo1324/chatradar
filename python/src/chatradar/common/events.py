"""The envelope of every event, and what a handler raises to get the event again."""

import json
import uuid
from datetime import UTC, datetime
from typing import Any, Self

from pydantic import BaseModel, Field

MAX_TEXT = 20_000


class Retry(Exception):
    """Try again later. The code is a short fixed word: it goes to the logs and the alerts."""

    def __init__(self, code: str) -> None:
        super().__init__(code)
        self.code = code


class Postpone(Exception):
    """Not now, though nothing failed: deliver the event again after so many seconds."""

    def __init__(self, seconds: float) -> None:
        super().__init__(seconds)
        self.seconds = seconds


def utc_text(moment: datetime) -> str:
    """`2026-12-20T15:04:05Z`."""
    return moment.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")


def utc_now() -> str:
    return utc_text(datetime.now(UTC))


def new_id() -> str:
    return uuid.uuid4().hex


class Event(BaseModel):
    v: int = 1
    id: str
    type: str
    ts: datetime
    source: str
    payload: dict[str, Any]
    # Which delivery this is, from 1. Not a part of the envelope.
    attempt: int = Field(default=1, exclude=True)

    @classmethod
    def create(
        cls, source: str, subject: str, payload: dict[str, Any], event_id: str | None = None
    ) -> Self:
        return cls(
            id=event_id or new_id(),
            type=subject,
            ts=datetime.now(UTC),
            source=source,
            payload=payload,
        )

    @classmethod
    def decode(cls, data: bytes, attempt: int = 1) -> Self:
        """Raises ValueError when the bytes are not an envelope."""
        event = cls.model_validate_json(data)
        event.attempt = attempt
        return event

    def encode(self) -> bytes:
        body = {
            "v": self.v,
            "id": self.id,
            "type": self.type,
            "ts": utc_text(self.ts),
            "source": self.source,
            "payload": self.payload,
        }
        return json.dumps(body, ensure_ascii=False, separators=(",", ":")).encode()
