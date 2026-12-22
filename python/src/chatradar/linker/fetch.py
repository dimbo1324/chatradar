"""One guarded HTTP request, the pauses between them and robots.txt."""

import asyncio
import time
from collections.abc import Callable
from typing import NamedTuple
from urllib.robotparser import RobotFileParser

import httpx

from chatradar.linker.guard import PORTS, LinkError, Target, parse_target, redirect_target, resolve

USER_AGENT = "Mozilla/5.0 (compatible; chatradar/1.0)"
ROBOTS_NAME = "chatradar"
ROBOTS_SECONDS = 24 * 3600
ROBOTS_BYTES = 512 * 1024
ROBOTS_REDIRECTS = 3
_REMEMBERED = 2000


class Answer(NamedTuple):
    status: int
    # Where the server sends us, already absolute.
    location: str | None
    content_type: str
    body: bytes


class Fetcher:
    def __init__(self, timeout: float, max_bytes: int, interval: float) -> None:
        self._timeout = timeout
        self._max_bytes = max_bytes
        self._interval = interval
        self._next_at: dict[str, float] = {}
        self._robots: dict[str, tuple[float, RobotFileParser | None]] = {}

    async def _wait_turn(self, host: str) -> None:
        now = time.monotonic()
        if len(self._next_at) > _REMEMBERED:
            self._next_at = {key: at for key, at in self._next_at.items() if at > now}
        at = max(now, self._next_at.get(host, 0.0))
        # Taken before the wait, so that another worker gets the turn after this one.
        self._next_at[host] = at + self._interval
        await asyncio.sleep(at - now)

    async def get(
        self, target: Target, accept: Callable[[str], bool], max_bytes: int | None = None
    ) -> Answer:
        """Returns a redirect instead of following it. Reads a body only of an accepted type."""
        limit = max_bytes or self._max_bytes
        await self._wait_turn(target.host)
        address = await resolve(target.host, PORTS[target.scheme])
        shown = f"[{address}]" if ":" in address else address
        host = f"[{target.host}]" if ":" in target.host else target.host
        try:
            # The whole answer has a limit of its own: a server may send a byte at a time.
            async with asyncio.timeout(self._timeout * 2), self._client() as client:
                async with client.stream(
                    "GET",
                    f"{target.scheme}://{shown}{target.path}",
                    headers={"Host": host},
                    # The certificate is checked against the name, not the address.
                    extensions={"sni_hostname": target.host},
                ) as response:
                    kind = response.headers.get("content-type", "").split(";")[0].strip().lower()
                    location = response.headers.get("location")
                    if response.status_code in (301, 302, 303, 307, 308) and location:
                        there = redirect_target(target.url, location)
                        return Answer(response.status_code, there, kind, b"")
                    if response.status_code != 200 or not accept(kind):
                        return Answer(response.status_code, None, kind, b"")
                    return Answer(200, None, kind, await self._read(response, limit))
        except (httpx.TimeoutException, TimeoutError):
            raise LinkError("timeout", again=True) from None
        except (httpx.HTTPError, httpx.InvalidURL, httpx.StreamError):
            raise LinkError("connection", again=True) from None

    def _client(self) -> httpx.AsyncClient:
        # A client for one request: a connection must never be used again for another name on the
        # same address. No proxy from the environment, which would resolve the name by itself.
        return httpx.AsyncClient(
            timeout=self._timeout,
            follow_redirects=False,
            trust_env=False,
            headers={
                "User-Agent": USER_AGENT,
                "Accept": "text/html,application/xhtml+xml,application/pdf;q=0.9,*/*;q=0.5",
                "Accept-Language": "ru,es;q=0.8,en;q=0.7",
            },
        )

    @staticmethod
    async def _read(response: httpx.Response, limit: int) -> bytes:
        size = response.headers.get("content-length", "")
        if size.isdecimal() and int(size) > limit:
            raise LinkError("too_large")
        body = bytearray()
        async for chunk in response.aiter_bytes():
            body += chunk
            if len(body) > limit:
                raise LinkError("too_large")
        return bytes(body)

    async def allowed(self, target: Target) -> bool:
        """What robots.txt says. Raises LinkError when the server does not answer."""
        origin = f"{target.scheme}://{target.host}"
        kept = self._robots.get(origin)
        if kept is None or kept[0] < time.monotonic():
            if len(self._robots) > _REMEMBERED:
                self._robots.clear()
            kept = (time.monotonic() + ROBOTS_SECONDS, await self._load_robots(target))
            self._robots[origin] = kept
        return kept[1] is None or kept[1].can_fetch(ROBOTS_NAME, target.url)

    async def _load_robots(self, target: Target) -> RobotFileParser | None:
        """None when there are no rules."""
        url = f"{target.scheme}://{f'[{target.host}]' if ':' in target.host else target.host}"
        url += "/robots.txt"
        for _ in range(ROBOTS_REDIRECTS + 1):
            answer = await self.get(parse_target(url), lambda _: True, ROBOTS_BYTES)
            if answer.location:
                url = answer.location
                continue
            if answer.status >= 500:
                raise LinkError("robots_unavailable", again=True)
            if answer.status != 200:
                return None
            rules = RobotFileParser()
            rules.parse(answer.body.decode("utf-8", errors="replace").splitlines())
            return rules
        return None
