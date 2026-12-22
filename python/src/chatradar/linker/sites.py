"""Links that are not ordinary pages."""

import re
from urllib.parse import parse_qs, urlsplit

_TELEGRAM = {"t.me", "telegram.me", "telegram.dog", "telegram.org"}
_YOUTUBE = {"youtube.com", "youtube-nocookie.com"}
_VIDEO_ID = re.compile(r"[A-Za-z0-9_-]{11}")


def _host(url: str) -> str:
    try:
        host = (urlsplit(url).hostname or "").lower().rstrip(".")
    except ValueError:
        return ""
    for prefix in ("www.", "m.", "music."):
        host = host.removeprefix(prefix)
    return host


def is_telegram(url: str) -> bool:
    return _host(url) in _TELEGRAM


def youtube_id(url: str) -> str | None:
    """The id of the video when the link leads to one."""
    host = _host(url)
    if host not in _YOUTUBE and host != "youtu.be":
        return None
    parts = urlsplit(url)
    steps = [step for step in parts.path.split("/") if step]
    if host == "youtu.be":
        found = steps[0] if steps else ""
    elif steps and steps[0] in ("shorts", "live", "embed", "v") and len(steps) > 1:
        found = steps[1]
    else:
        found = parse_qs(parts.query).get("v", [""])[0]
    return found if _VIDEO_ID.fullmatch(found) else None
