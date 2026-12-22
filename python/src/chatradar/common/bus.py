"""NATS: publishing, durable consumers and request-reply."""

import asyncio
import json
import logging
from collections.abc import Awaitable, Callable
from contextlib import suppress
from typing import Any

import nats
import nats.errors
from nats.aio.client import Client
from nats.aio.msg import Msg
from nats.js import JetStreamContext
from nats.js.api import AckPolicy, ConsumerConfig
from nats.js.kv import KeyValue

from chatradar.common.events import Event, Postpone, Retry

log = logging.getLogger(__name__)

MAX_DELIVERIES = 5
RETRY_DELAYS = (10, 60, 300, 1800)
ACK_WAIT = 60
FETCH_TIMEOUT = 5
PUBLISH_ATTEMPTS = 4

Handler = Callable[[Event], Awaitable[None]]
RequestHandler = Callable[[str, dict[str, Any]], Awaitable[dict[str, Any]]]


class Bus:
    def __init__(self, service: str, url: str, stop: asyncio.Event) -> None:
        self.service = service
        self._url = url
        self._stop = stop
        self._tasks: set[asyncio.Task[None]] = set()
        self._nc: Client
        self._js: JetStreamContext

    async def connect(self) -> bool:
        """Waits for the server as long as it takes; False when the service was stopped before."""
        connecting = asyncio.create_task(
            nats.connect(
                self._url,
                name=self.service,
                max_reconnect_attempts=-1,
                reconnect_time_wait=2,
                error_cb=self._on_error,
                disconnected_cb=self._on_disconnected,
                reconnected_cb=self._on_reconnected,
            )
        )
        stopping = asyncio.create_task(self._stop.wait())
        await asyncio.wait({connecting, stopping}, return_when=asyncio.FIRST_COMPLETED)
        stopping.cancel()
        if not connecting.done():
            connecting.cancel()
            return False
        self._nc = connecting.result()
        self._js = self._nc.jetstream()
        log.info("connected to nats")
        return True

    async def close(self) -> None:
        with suppress(nats.errors.Error, TimeoutError):
            await asyncio.wait_for(self._nc.flush(), 5)
        with suppress(nats.errors.Error, TimeoutError):
            await self._nc.close()

    async def _on_error(self, error: Exception) -> None:
        log.warning("nats error", extra={"code": type(error).__name__})

    async def _on_disconnected(self) -> None:
        log.warning("disconnected from nats")

    async def _on_reconnected(self) -> None:
        log.info("reconnected to nats")

    async def _sleep(self, seconds: float) -> None:
        with suppress(TimeoutError):
            await asyncio.wait_for(self._stop.wait(), seconds)

    # Publishing

    async def publish(
        self, subject: str, payload: dict[str, Any], event_id: str | None = None
    ) -> None:
        """Into JetStream. Returns after the server has stored the event, or raises."""
        event = Event.create(self.service, subject, payload, event_id)
        for attempt in range(1, PUBLISH_ATTEMPTS + 1):
            try:
                await self._js.publish(
                    subject, event.encode(), timeout=10, headers={"Nats-Msg-Id": event.id}
                )
                return
            except (nats.errors.Error, TimeoutError):
                if attempt == PUBLISH_ATTEMPTS:
                    raise
                await asyncio.sleep(attempt)

    async def publish_plain(self, subject: str, payload: dict[str, Any]) -> None:
        """An envelope that nobody stores: heartbeats and statuses."""
        with suppress(nats.errors.Error):
            await self._nc.publish(subject, Event.create(self.service, subject, payload).encode())

    async def alert(
        self, level: str, code: str, text: str, details: dict[str, Any] | None = None
    ) -> None:
        """Tells the owner. The text is in Russian. A lost alert must not stop the work."""
        payload = {"level": level, "code": code, "text": text, "details": details or {}}
        try:
            await self.publish("evt.alert", payload)
        except (nats.errors.Error, TimeoutError):
            log.error("alert was not sent", extra={"code": code})

    async def key_value(self, bucket: str) -> KeyValue:
        """A bucket that the Go side has made. Raises while there is none."""
        return await self._js.key_value(bucket)

    # Request-reply

    async def request(self, subject: str, body: dict[str, Any], timeout: float) -> dict[str, Any]:
        message = await self._nc.request(subject, json.dumps(body).encode(), timeout=timeout)
        return json.loads(message.data)

    async def serve(self, subject: str, handler: RequestHandler, queue: str = "") -> None:
        """Answers requests, each in a task of its own, so a slow one does not hold the others."""

        async def on_message(message: Msg) -> None:
            task = asyncio.create_task(self._answer(message, handler))
            self._tasks.add(task)
            task.add_done_callback(self._tasks.discard)

        await self._nc.subscribe(subject, queue=queue, cb=on_message)

    async def _answer(self, message: Msg, handler: RequestHandler) -> None:
        try:
            body = json.loads(message.data or b"{}")
        except ValueError:
            body = None
        if not isinstance(body, dict):
            reply: dict[str, Any] = {"ok": False, "error": "bad_request"}
        else:
            try:
                reply = await handler(message.subject, body)
            except Exception:
                log.exception("request failed", extra={"subject": message.subject})
                reply = {"ok": False, "error": "internal"}
        if message.reply:
            with suppress(nats.errors.Error):
                await message.respond(json.dumps(reply, ensure_ascii=False).encode())

    # Consumers

    async def consume(
        self,
        stream: str,
        subjects: list[str],
        handler: Handler,
        *,
        workers: int = 1,
        gave_up: Handler | None = None,
    ) -> None:
        """Hands events to the handler until the service stops.

        An event is acknowledged after the handler returned. After the last failed delivery
        `gave_up` gets the event, to record the failure.
        """
        async with asyncio.TaskGroup() as group:
            for _ in range(workers):
                group.create_task(self._consume(stream, subjects, handler, gave_up))

    async def _consume(
        self, stream: str, subjects: list[str], handler: Handler, gave_up: Handler | None
    ) -> None:
        while subscription := await self._subscribe(stream, subjects):
            try:
                while not self._stop.is_set():
                    if not self._nc.is_connected:
                        await self._sleep(1)
                        continue
                    try:
                        messages = await subscription.fetch(1, timeout=FETCH_TIMEOUT)
                    except TimeoutError:
                        continue
                    for message in messages:
                        await self._deliver(message, handler, gave_up)
                return
            except (nats.errors.Error, TimeoutError) as error:
                log.warning(
                    "consumer interrupted", extra={"stream": stream, "code": type(error).__name__}
                )
                await self._sleep(5)
            finally:
                with suppress(nats.errors.Error):
                    await subscription.unsubscribe()

    async def _subscribe(
        self, stream: str, subjects: list[str]
    ) -> JetStreamContext.PullSubscription | None:
        """Creates the consumer if needed; waits for the stream, which the Go side makes."""
        config = ConsumerConfig(
            durable_name=self.service,
            filter_subjects=subjects,
            ack_policy=AckPolicy.EXPLICIT,
            ack_wait=ACK_WAIT,
            max_deliver=MAX_DELIVERIES,
        )
        waiting = False
        while not self._stop.is_set():
            try:
                await self._js.add_consumer(stream, config)
                return await self._js.pull_subscribe_bind(self.service, stream)
            except (nats.errors.Error, TimeoutError) as error:
                if not waiting:
                    log.info(
                        "waiting for a stream",
                        extra={"stream": stream, "code": type(error).__name__},
                    )
                waiting = True
                await self._sleep(5)
        return None

    async def _deliver(self, message: Msg, handler: Handler, gave_up: Handler | None) -> None:
        try:
            event = Event.decode(message.data, message.metadata.num_delivered)
        except ValueError:
            log.error("not an event", extra={"subject": message.subject})
            await message.term()
            return
        working = asyncio.create_task(self._keep_working(message))
        try:
            await handler(event)
        except Postpone as pause:
            await self._postpone(message, event, pause.seconds)
        except Exception as error:
            await self._failed(message, event, error, gave_up)
        else:
            await message.ack()
        finally:
            working.cancel()

    async def _keep_working(self, message: Msg) -> None:
        while True:
            await asyncio.sleep(ACK_WAIT / 3)
            with suppress(nats.errors.Error):
                await message.in_progress()

    async def _postpone(self, message: Msg, event: Event, seconds: float) -> None:
        """A fresh event waits as it is. One delivered before is replaced by a fresh copy, so
        waiting never uses up the deliveries."""
        if event.attempt == 1:
            await message.nak(seconds)
            return
        await self.publish(event.type, event.payload)
        await message.ack()

    async def _failed(
        self, message: Msg, event: Event, error: Exception, gave_up: Handler | None
    ) -> None:
        fields = {"subject": event.type, "event_id": event.id, "attempt": event.attempt}
        if isinstance(error, Retry):
            code = error.code
            log.warning("event failed", extra=fields | {"code": code})
        else:
            code = type(error).__name__
            log.error("event failed", extra=fields | {"code": code}, exc_info=error)
        if event.attempt < MAX_DELIVERIES:
            await message.nak(RETRY_DELAYS[event.attempt - 1])
            return
        if gave_up:
            try:
                await gave_up(event)
            except Exception:
                log.exception("the failure was not recorded", extra=fields)
        log.error("event given up", extra=fields | {"code": code})
        await message.term()
        await self.alert(
            "warning",
            "job_failed",
            f"Сервис {self.service} {MAX_DELIVERIES} раз не справился с заданием {event.type}.",
            {
                "service": self.service,
                "subject": event.type,
                "event_id": event.id,
                "error": code,
            },
        )
