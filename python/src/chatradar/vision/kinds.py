"""What a file is, by its type and name."""

from pathlib import PurePath
from typing import Literal

Kind = Literal["picture", "pdf", "docx", "text"]

_DOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
_PICTURES = {"image/jpeg", "image/png", "image/webp", "image/bmp", "image/tiff", "image/gif"}
_TEXTS = {"application/json", "application/xml", "application/yaml", "application/x-yaml"}
_SUFFIXES: dict[str, Kind] = {
    ".jpg": "picture",
    ".jpeg": "picture",
    ".png": "picture",
    ".webp": "picture",
    ".bmp": "picture",
    ".tif": "picture",
    ".tiff": "picture",
    ".pdf": "pdf",
    ".docx": "docx",
    ".txt": "text",
    ".md": "text",
    ".csv": "text",
    ".log": "text",
    ".json": "text",
    ".yaml": "text",
    ".yml": "text",
}


def file_kind(media_type: str, mime: str, file_name: str) -> Kind | None:
    """None for a file nobody here can read."""
    if media_type == "photo":
        return "picture"
    mime = mime.split(";")[0].strip().lower()
    if mime in _PICTURES:
        return "picture"
    if mime == "application/pdf":
        return "pdf"
    if mime == _DOCX:
        return "docx"
    if mime.startswith("text/") or mime in _TEXTS:
        return "text"
    # Telegram clients often call everything application/octet-stream.
    return _SUFFIXES.get(PurePath(file_name).suffix.lower())
