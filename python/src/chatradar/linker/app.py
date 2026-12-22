"""link.found in, enrich.link out."""

import asyncio
import logging

from pydantic import BaseModel

from chatradar.common.documents import plain_text
from chatradar.common.events import Event, Retry
from chatradar.common.isolated import ParseError, run_isolated
from chatradar.common.service import Runtime
from chatradar.linker.extract import HTML_TYPES, PDF_TYPE, Page, html_page, is_readable, pdf_page
from chatradar.linker.fetch import Fetcher
from chatradar.linker.guard import LinkError, parse_target
from chatradar.linker.settings import LinkerSettings
from chatradar.linker.sites import is_telegram, youtube_id
from chatradar.linker.youtube import video_info, video_page

log = logging.getLogger(__name__)

MAX_REDIRECTS = 5
# A page that does not open is not worth the full five deliveries.
MAX_ATTEMPTS = 3
PARSE_SECONDS = 40


class LinkFound(BaseModel):
    url_hash: str
    url: str


class Linker:
    def __init__(self, runtime: Runtime, settings: LinkerSettings) -> None:
        self._bus = runtime.bus
        self._fetcher = Fetcher(
            settings.linker_timeout,
            int(settings.linker_max_mb * 1024 * 1024),
            settings.linker_host_interval,
        )

    async def handle(self, event: Event) -> None:
        link = LinkFound.model_validate(event.payload)
        try:
            url, page = await self._read(link.url)
        except LinkError as error:
            if error.again and event.attempt < MAX_ATTEMPTS:
                raise Retry(error.code) from None
            status = "skipped" if error.skipped else "failed"
            await self._report(event, link.url_hash, status, error=error.code)
            return
        await self._report(event, link.url_hash, "done", url, page)

    async def gave_up(self, event: Event) -> None:
        link = LinkFound.model_validate(event.payload)
        await self._report(event, link.url_hash, "failed", error="internal")

    async def _report(
        self,
        event: Event,
        url_hash: str,
        status: str,
        final_url: str = "",
        page: Page | None = None,
        error: str = "",
    ) -> None:
        payload = {
            "url_hash": url_hash,
            "status": status,
            "final_url": final_url,
            "title": page.title if page else "",
            "text": page.text if page else "",
            "lang": page.lang if page else "",
            "error": error,
        }
        await self._bus.publish("enrich.link", payload, f"{event.id}:enrich")
        log.info("link read", extra={"url_hash": url_hash, "status": status, "code": error})

    async def _read(self, url: str) -> tuple[str, Page]:
        """The final address and what is there."""
        for _ in range(MAX_REDIRECTS + 1):
            if is_telegram(url):
                raise LinkError("telegram_link", skipped=True)
            if video_id := youtube_id(url):
                info = await asyncio.to_thread(video_info, video_id)
                page = await video_page(info, self._fetcher)
                return f"https://www.youtube.com/watch?v={video_id}", page
            target = parse_target(url)
            if not await self._fetcher.allowed(target):
                raise LinkError("robots", skipped=True)
            answer = await self._fetcher.get(target, is_readable)
            if answer.location:
                url = answer.location
                continue
            if answer.status != 200:
                again = answer.status == 429 or answer.status >= 500
                raise LinkError(f"http_{answer.status}", again=again)
            if not is_readable(answer.content_type):
                raise LinkError("unsupported_type", skipped=True)
            return target.url, await self._parse(answer.content_type, answer.body)
        raise LinkError("too_many_redirects")

    async def _parse(self, content_type: str, body: bytes) -> Page:
        try:
            if content_type in HTML_TYPES:
                return await run_isolated(html_page, body, timeout=PARSE_SECONDS)
            if content_type == PDF_TYPE:
                return await run_isolated(pdf_page, body, timeout=PARSE_SECONDS)
        except ParseError as error:
            raise LinkError(error.code) from None
        return Page("", plain_text(body))


async def main(runtime: Runtime, settings: LinkerSettings) -> None:
    linker = Linker(runtime, settings)
    await runtime.bus.consume(
        "LINK",
        ["link.found"],
        linker.handle,
        workers=settings.linker_workers,
        gave_up=linker.gave_up,
    )
