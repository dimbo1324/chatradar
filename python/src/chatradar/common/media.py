"""The payloads of media.* and enrich.media."""

from typing import Self

from pydantic import BaseModel


class MediaFound(BaseModel):
    chat_id: int
    msg_id: int
    type: str
    mime: str = ""
    # Relative to the archive.
    path: str
    sha256: str
    size: int = 0
    duration: int = 0
    file_name: str = ""
    lang_hint: str = ""
    local_only: bool = False


class MediaResult(BaseModel):
    sha256: str
    status: str
    text: str = ""
    description: str = ""
    model: str = ""
    error: str = ""

    @classmethod
    def failed(cls, sha256: str, code: str) -> Self:
        return cls(sha256=sha256, status="failed", error=code)

    @classmethod
    def skipped(cls, sha256: str, code: str) -> Self:
        return cls(sha256=sha256, status="skipped", error=code)
