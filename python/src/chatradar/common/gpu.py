"""Turns on the video card: a small one holds one model at a time.

The lock is a key in a bucket of NATS, see "The video card" in contracts/services.md.
"""

import asyncio
import json
import logging
import time
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager, suppress
from dataclasses import dataclass

import nats.errors
from nats.js.errors import NotFoundError
from nats.js.kv import KeyValue

from chatradar.common.events import Postpone, new_id
from chatradar.common.service import Runtime

log = logging.getLogger(__name__)

BUCKET = "locks"
KEY = "gpu"
RETRY_SECONDS = 2
RENEW_SECONDS = 20
# A little longer than the others wait between two tries.
PAUSE_SECONDS = 3


@dataclass
class _Lease:
    bucket: KeyValue
    value: bytes
    # The last known revision of the key; None when the key is not ours.
    revision: int | None = None

    async def recheck(self) -> None:
        """An answer may get lost after the server did its part: the token tells whose key it is.

        When the server does not answer here either, everything stays as it was.
        """
        try:
            entry = await self.bucket.get(KEY)
        except NotFoundError:
            self.revision = None
        except Exception as error:
            log.debug("the video card lock was not read", extra={"code": type(error).__name__})
        else:
            self.revision = entry.revision if entry.value == self.value else None


class GpuLock:
    """Does nothing when it is not enabled."""

    def __init__(
        self,
        runtime: Runtime,
        enabled: bool,
        *,
        retry_seconds: float = RETRY_SECONDS,
        renew_seconds: float = RENEW_SECONDS,
        pause_seconds: float = PAUSE_SECONDS,
    ) -> None:
        self.enabled = enabled
        self._runtime = runtime
        self._retry_seconds = retry_seconds
        self._renew_seconds = renew_seconds
        self._pause_seconds = pause_seconds
        self._not_before = 0.0

    @asynccontextmanager
    async def held(self) -> AsyncIterator[None]:
        """Waits for the card as long as it takes. The caller frees its memory before the end.

        Raises Postpone when the service is stopped before the card is free.
        """
        if not self.enabled:
            yield
            return
        lease = await self._take()
        done = asyncio.Event()
        renewing = asyncio.create_task(self._renew(lease, done))
        cancelled = False
        try:
            yield
        except asyncio.CancelledError:
            cancelled = True
            raise
        finally:
            # Not cancelled but asked to end: a renewal cut in the middle would lose the revision.
            done.set()
            await asyncio.wait({renewing})
            # A cancelled service is about to be killed, and its thread may still compute on the
            # card. The key is left to its TTL then.
            if not cancelled:
                await self._release(lease)
                self._not_before = time.monotonic() + self._pause_seconds

    async def _take(self) -> _Lease:
        # With a queue of files this service would take the card again before anybody else looks.
        pause = self._not_before - time.monotonic()
        if pause > 0:
            await self._runtime.sleep(pause)
        value = json.dumps({"owner": self._runtime.service, "token": new_id()}).encode()
        lease: _Lease | None = None
        waiting = False
        while not self._runtime.stop.is_set():
            try:
                if lease is None:
                    lease = _Lease(await self._runtime.bus.key_value(BUCKET), value)
                lease.revision = await lease.bucket.create(KEY, value)
                return lease
            except (nats.errors.Error, TimeoutError) as error:
                # Somebody holds the card, the Go side has not made the bucket yet, or no NATS.
                if not waiting:
                    log.info("waiting for the video card", extra={"code": type(error).__name__})
                waiting = True
            if lease is not None:
                await lease.recheck()
                if lease.revision is not None:
                    return lease
            await self._runtime.sleep(self._retry_seconds)
        raise Postpone(1)

    async def _renew(self, lease: _Lease, done: asyncio.Event) -> None:
        """Whatever happens here, the work in hand goes on."""
        while True:
            with suppress(TimeoutError):
                await asyncio.wait_for(done.wait(), self._renew_seconds)
            if done.is_set():
                return
            try:
                lease.revision = await lease.bucket.update(KEY, lease.value, last=lease.revision)
            except Exception as error:
                log.warning(
                    "the video card lock was not renewed", extra={"code": type(error).__name__}
                )
                await lease.recheck()
                if lease.revision is None:
                    log.warning("the video card lock is lost")
                    return

    async def _release(self, lease: _Lease) -> None:
        # The second try is for a revision that has changed without our knowing it.
        for _ in range(2):
            if lease.revision is None:
                return
            try:
                await lease.bucket.delete(KEY, last=lease.revision)
                return
            except Exception as error:
                log.warning(
                    "the video card lock was not released", extra={"code": type(error).__name__}
                )
                await lease.recheck()
