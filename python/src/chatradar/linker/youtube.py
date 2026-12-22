"""Metadata and subtitles of a video. The address is built from the id alone, never taken from a
message, so yt-dlp only talks to YouTube."""

import json
import logging
from typing import Any

from chatradar.common.documents import tidy
from chatradar.linker.extract import Page
from chatradar.linker.fetch import Fetcher
from chatradar.linker.guard import LinkError, parse_target

LANGUAGES = ("ru", "es", "en")
_MAX_DESCRIPTION = 3000


def video_info(video_id: str) -> dict[str, Any]:
    """Blocks. Nothing is downloaded but the description of the video."""
    import yt_dlp

    # yt-dlp writes addresses and titles into its messages.
    silent = logging.getLogger("yt-dlp-silent")
    silent.disabled = True
    options = {
        "quiet": True,
        "no_warnings": True,
        "logger": silent,
        "skip_download": True,
        "noplaylist": True,
        "ignore_no_formats_error": True,
        "socket_timeout": 15,
        "cachedir": False,
    }
    try:
        with yt_dlp.YoutubeDL(options) as downloader:
            info = downloader.extract_info(
                f"https://www.youtube.com/watch?v={video_id}", download=False
            )
    except yt_dlp.utils.DownloadError:
        raise LinkError("video_unavailable", again=True) from None
    return info or {}


def subtitle_url(info: dict[str, Any]) -> tuple[str, str] | None:
    """Language and address of the best subtitles: written by people first, then made by the machine
    in the language of the video itself."""
    written = info.get("subtitles") or {}
    automatic = info.get("automatic_captions") or {}
    spoken = str(info.get("language") or "").split("-")[0]
    wanted = [lang for lang in (spoken, *LANGUAGES) if lang]
    choices = [(written, lang) for lang in wanted]
    choices += [(written, lang) for lang in written if lang != "live_chat"]
    choices += [(automatic, f"{lang}-orig") for lang in wanted]
    choices += [(automatic, lang) for lang in wanted]
    for tracks, lang in choices:
        for track in tracks.get(lang) or []:
            if track.get("ext") == "json3" and track.get("url"):
                return lang.split("-")[0], track["url"]
    return None


def subtitle_text(data: bytes) -> str:
    try:
        events = json.loads(data).get("events") or []
        lines = [
            "".join(segment.get("utf8", "") for segment in event.get("segs") or [])
            for event in events
        ]
    except (ValueError, AttributeError, TypeError):
        return ""
    return " ".join(" ".join(lines).split())


async def video_page(info: dict[str, Any], fetcher: Fetcher) -> Page:
    title = tidy(str(info.get("title") or ""))[:300]
    channel = tidy(str(info.get("channel") or info.get("uploader") or ""))[:200]
    description = tidy(str(info.get("description") or ""))[:_MAX_DESCRIPTION]
    lang, spoken = str(info.get("language") or "").split("-")[0], ""
    if found := subtitle_url(info):
        target = parse_target(found[1])
        # Without the subtitles the description is still worth keeping.
        if target.host == "youtube.com" or target.host.endswith(".youtube.com"):
            try:
                answer = await fetcher.get(target, lambda _: True)
                lang, spoken = found[0], subtitle_text(answer.body)
            except LinkError:
                pass
    text = tidy("\n\n".join(part for part in (channel, description, spoken) if part))
    if not title and not text:
        raise LinkError("no_text")
    return Page(title, text, lang if len(lang) == 2 else "")
