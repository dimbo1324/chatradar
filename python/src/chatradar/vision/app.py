"""media.photo and media.document in, enrich.media out."""

import asyncio
import logging

from chatradar.common.documents import docx_text, pdf_text, plain_text
from chatradar.common.events import Event, Retry
from chatradar.common.gpu import GpuLock
from chatradar.common.isolated import ParseError, run_isolated
from chatradar.common.media import MediaFound, MediaResult
from chatradar.common.paths import PathError, archive_file
from chatradar.common.service import Runtime
from chatradar.vision.describe import DescribeError, Describer
from chatradar.vision.kinds import file_kind
from chatradar.vision.picture import is_little, picture_text, small_jpeg
from chatradar.vision.settings import VisionSettings

log = logging.getLogger(__name__)

PARSE_SECONDS = 60


class Vision:
    def __init__(self, runtime: Runtime, settings: VisionSettings) -> None:
        self._bus = runtime.bus
        self._settings = settings
        self._describer = Describer(settings)
        self._card = GpuLock(runtime, settings.gpu_lock)

    async def handle(self, event: Event) -> None:
        media = MediaFound.model_validate(event.payload)
        try:
            result = await self._read(media, event.attempt)
        except (ParseError, PathError) as error:
            if error.code == "missing_file" and event.attempt < 3:
                raise Retry(error.code) from None
            if error.code == "no_tesseract":
                # The service is broken, not the file.
                raise Retry(error.code) from None
            result = MediaResult.failed(media.sha256, error.code)
        await self._report(event, result)
        log.info(
            "file read",
            extra={
                "sha256": media.sha256,
                "status": result.status,
                "code": result.error,
                "characters": len(result.text),
                "described": bool(result.description),
            },
        )

    async def gave_up(self, event: Event) -> None:
        media = MediaFound.model_validate(event.payload)
        await self._report(event, MediaResult.failed(media.sha256, "internal"))

    async def _report(self, event: Event, result: MediaResult) -> None:
        await self._bus.publish("enrich.media", result.model_dump(), f"{event.id}:enrich")

    async def _read(self, media: MediaFound, attempt: int) -> MediaResult:
        kind = file_kind(media.type, media.mime, media.file_name)
        if kind is None:
            return MediaResult.skipped(media.sha256, "unsupported_type")
        path = archive_file(self._settings.archive_dir, media.path)
        if path.stat().st_size > self._settings.vision_max_mb * 1024 * 1024:
            return MediaResult.skipped(media.sha256, "too_large")
        data = await asyncio.to_thread(path.read_bytes)
        if kind == "picture":
            return await self._picture(media.sha256, data, attempt)
        if kind == "pdf":
            title, body = await run_isolated(pdf_text, data, timeout=PARSE_SECONDS)
            text, model = body or title, "pypdf"
        elif kind == "docx":
            text, model = await run_isolated(docx_text, data, timeout=PARSE_SECONDS), "python-docx"
        else:
            text, model = plain_text(data), "plain"
        if not text:
            # A scan, for instance: a PDF made of pictures.
            return MediaResult.skipped(media.sha256, "no_text")
        return MediaResult(sha256=media.sha256, status="done", text=text, model=model)

    async def _picture(self, sha256: str, data: bytes, attempt: int) -> MediaResult:
        seconds = self._settings.ocr_timeout
        text = await run_isolated(
            picture_text, data, self._settings.ocr_langs, seconds, timeout=seconds + PARSE_SECONDS
        )
        description, model = "", "tesseract"
        if self._describer.enabled and is_little(text):
            jpeg = await run_isolated(small_jpeg, data, timeout=PARSE_SECONDS)
            try:
                description = await self._describe(jpeg)
                model = f"tesseract+{self._describer.model}"
            except DescribeError as error:
                if error.code == "model_unavailable" and attempt < 3:
                    raise Retry(error.code) from None
                # What OCR has found is worth keeping without the description.
                log.warning("picture not described", extra={"sha256": sha256, "code": error.code})
        return MediaResult(
            sha256=sha256, status="done", text=text, description=description, model=model
        )

    async def _describe(self, jpeg: bytes) -> str:
        async with self._card.held():
            try:
                return await self._describer.describe(jpeg)
            finally:
                if self._card.enabled:
                    await self._describer.unload()


async def main(runtime: Runtime, settings: VisionSettings) -> None:
    vision = Vision(runtime, settings)
    await runtime.bus.consume(
        "MEDIA", ["media.photo", "media.document"], vision.handle, gave_up=vision.gave_up
    )
