"""The life cycle of a service: settings, logs, NATS, heartbeats, a quiet stop."""

import asyncio
import logging
import os
import signal
import sys
from collections.abc import Awaitable, Callable
from typing import Any

from chatradar.common.bus import Bus
from chatradar.common.events import utc_now
from chatradar.common.logs import setup_logging
from chatradar.common.settings import Settings, SettingsError

log = logging.getLogger(__name__)

HEARTBEAT_SECONDS = 30
STOP_SECONDS = 25


class Runtime:
    """What the main function of a service gets."""

    def __init__(self, service: str) -> None:
        self.service = service
        self.stop = asyncio.Event()
        self.started_at = utc_now()
        # Sent with every heartbeat.
        self.details: dict[str, Any] = {}
        self.bus: Bus

    async def sleep(self, seconds: float) -> bool:
        """False when the service was asked to stop meanwhile."""
        try:
            await asyncio.wait_for(self.stop.wait(), seconds)
        except TimeoutError:
            return True
        return False


def _listen_for_signals(stop: asyncio.Event) -> None:
    loop = asyncio.get_running_loop()
    names = ("SIGTERM", "SIGINT", "SIGBREAK")
    for signum in [getattr(signal, name) for name in names if hasattr(signal, name)]:
        try:
            loop.add_signal_handler(signum, stop.set)
        except NotImplementedError:
            # Windows.
            signal.signal(signum, lambda *_: loop.call_soon_threadsafe(stop.set))


async def _heartbeat(runtime: Runtime) -> None:
    while True:
        payload = {
            "service": runtime.service,
            "started_at": runtime.started_at,
            "details": runtime.details,
        }
        await runtime.bus.publish_plain("evt.heartbeat", payload)
        await asyncio.sleep(HEARTBEAT_SECONDS)


async def _run[S: Settings](
    service: str, settings: S, main: Callable[[Runtime, S], Awaitable[None]]
) -> int:
    runtime = Runtime(service)
    _listen_for_signals(runtime.stop)
    runtime.bus = Bus(service, settings.nats_url, runtime.stop)
    if not await runtime.bus.connect():
        return 0
    log.info("started")
    heartbeat = asyncio.create_task(_heartbeat(runtime))
    working = asyncio.ensure_future(main(runtime, settings))
    stopping = asyncio.create_task(runtime.stop.wait())
    await asyncio.wait({working, stopping}, return_when=asyncio.FIRST_COMPLETED)
    # The main function sees the stop event itself; it is cancelled only when it takes too long.
    runtime.stop.set()
    _, late = await asyncio.wait({working}, timeout=STOP_SECONDS)
    if late:
        working.cancel()
        await asyncio.wait({working}, timeout=2)
    heartbeat.cancel()
    code = 0
    if working.done() and not working.cancelled() and (error := working.exception()):
        log.critical("the service failed", exc_info=error)
        code = 1
    await runtime.bus.close()
    log.info("stopped")
    if late:
        # A thread that still computes would hold the process; its event will be delivered again.
        logging.shutdown()
        os._exit(code)
    return code


def run_service[S: Settings](
    service: str, settings_type: type[S], main: Callable[[Runtime, S], Awaitable[None]]
) -> None:
    """Runs until a signal. `main` starts the work and returns after `runtime.stop` is set."""
    setup_logging(service, "info")
    try:
        settings = settings_type.load()
    except SettingsError as error:
        log.critical("wrong settings: %s", error)
        sys.exit(2)
    setup_logging(service, settings.log_level)
    sys.exit(asyncio.run(_run(service, settings, main)))
