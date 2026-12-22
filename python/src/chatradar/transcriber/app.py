"""media.voice, media.video_note and media.audio in, enrich.media out. One file at a time."""

import asyncio
import logging
import time
from datetime import datetime
from zoneinfo import ZoneInfo

from chatradar.common.events import Event, Postpone, Retry
from chatradar.common.gpu import GpuLock
from chatradar.common.media import MediaFound, MediaResult
from chatradar.common.paths import PathError, archive_file
from chatradar.common.service import Runtime
from chatradar.transcriber.night import NightWindow
from chatradar.transcriber.settings import TranscriberSettings
from chatradar.transcriber.whisper import UnreadableAudio, Whisper, hinted_language

log = logging.getLogger(__name__)


class Transcriber:
    def __init__(self, runtime: Runtime, settings: TranscriberSettings) -> None:
        self._bus = runtime.bus
        self._root = settings.archive_dir
        self._zone = ZoneInfo(settings.timezone)
        self._night = NightWindow.parse(settings.transcribe_night)
        self._day_seconds = settings.transcribe_day_minutes * 60
        self._whisper = Whisper(settings)
        self._card = GpuLock(runtime, settings.shares_card)

    async def handle(self, event: Event) -> None:
        media = MediaFound.model_validate(event.payload)
        if media.duration > self._day_seconds:
            wait = self._night.seconds_until(datetime.now(self._zone))
            if wait > 0:
                raise Postpone(wait)
        try:
            path = archive_file(self._root, media.path)
        except PathError as error:
            if error.code == "missing_file" and event.attempt < 3:
                raise Retry(error.code) from None
            await self._report(event, MediaResult.failed(media.sha256, error.code))
            return
        try:
            async with self._card.held():
                started = time.monotonic()
                text = await asyncio.to_thread(
                    self._whisper.transcribe, path, hinted_language(media.lang_hint)
                )
        except UnreadableAudio:
            await self._report(event, MediaResult.failed(media.sha256, "unreadable"))
            return
        result = MediaResult(
            sha256=media.sha256, status="done", text=text, model=self._whisper.name
        )
        await self._report(event, result)
        log.info(
            "transcribed",
            extra={
                "sha256": media.sha256,
                "duration": media.duration,
                "seconds": round(time.monotonic() - started, 1),
                "characters": len(text),
            },
        )

    async def gave_up(self, event: Event) -> None:
        media = MediaFound.model_validate(event.payload)
        await self._report(event, MediaResult.failed(media.sha256, "internal"))

    async def _report(self, event: Event, result: MediaResult) -> None:
        await self._bus.publish("enrich.media", result.model_dump(), f"{event.id}:enrich")


async def main(runtime: Runtime, settings: TranscriberSettings) -> None:
    transcriber = Transcriber(runtime, settings)
    await runtime.bus.consume(
        "MEDIA",
        ["media.voice", "media.video_note", "media.audio"],
        transcriber.handle,
        gave_up=transcriber.gave_up,
    )
