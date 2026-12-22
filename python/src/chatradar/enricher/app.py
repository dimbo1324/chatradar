"""Vectors for new and changed messages, ratings by the interests, topics on request."""

import asyncio
import logging
from datetime import datetime
from typing import Any

import asyncpg
from pydantic import AwareDatetime, BaseModel

from chatradar.common.events import Event
from chatradar.common.service import Runtime
from chatradar.enricher.database import Database, Key, vector_text
from chatradar.enricher.model import Embedder
from chatradar.enricher.relevance import Interest, Profile
from chatradar.enricher.settings import EnricherSettings
from chatradar.enricher.texts import MAX_CHARACTERS, embedded_text, text_sum
from chatradar.enricher.topics import build

log = logging.getLogger(__name__)

PAGE = 100
RATE_PAGE = 1000
BACKFILL_SECONDS = 600
INTERESTS_SECONDS = 60
MAX_RPC_TEXTS = 64


class Messages(BaseModel):
    chat_id: int
    msg_ids: list[int]


class Period(BaseModel):
    period_from: AwareDatetime
    period_to: AwareDatetime


class Enricher:
    def __init__(self, runtime: Runtime, settings: EnricherSettings, database: Database) -> None:
        self._runtime = runtime
        self._settings = settings
        self._database = database
        self._embedder = Embedder(settings)
        # One change of vectors at a time, or an older text could be written over a newer one.
        self._lock = asyncio.Lock()
        self._profiles: dict[Interest, Profile] = {}

    async def run(self) -> None:
        bus = self._runtime.bus
        await bus.serve("rpc.embed", self._on_embed, queue="enricher")
        if not await self._load_model():
            return
        async with asyncio.TaskGroup() as group:
            group.create_task(self._watch_interests())
            group.create_task(self._backfill())
            subjects = ["msg.ingested", "msg.edited", "msg.deleted", "msg.enriched"]
            group.create_task(bus.consume("MSG", subjects, self._on_messages))
            group.create_task(bus.consume("JOB", ["job.topics.build"], self._on_topics))

    async def _load_model(self) -> bool:
        """False when the service was stopped before."""
        while True:
            try:
                await self._embedder.load()
                return True
            except Exception as error:
                # No network for the download, most often.
                log.error("the model is not loaded", exc_info=error)
            if not await self._runtime.sleep(60):
                return False

    async def _on_embed(self, _: str, body: dict[str, Any]) -> dict[str, Any]:
        texts = body.get("texts")
        if not isinstance(texts, list) or not all(isinstance(text, str) for text in texts):
            return {"error": "bad_request"}
        if not 0 < len(texts) <= MAX_RPC_TEXTS:
            return {"error": "bad_request"}
        if not self._embedder.ready:
            return {"error": "not_ready"}
        vectors = await self._embedder.embed([text[:MAX_CHARACTERS] for text in texts])
        rounded = [[round(number, 6) for number in vector] for vector in vectors]
        return {"model": self._embedder.name, "vectors": rounded}

    # Vectors

    async def _on_messages(self, event: Event) -> None:
        messages = Messages.model_validate(event.payload)
        # One statement cannot change a row twice.
        ids = sorted(set(messages.msg_ids))
        for start in range(0, len(ids), PAGE):
            page = ids[start : start + PAGE]
            await self._refresh([(messages.chat_id, msg_id) for msg_id in page])

    async def _refresh(self, keys: list[Key]) -> None:
        """Brings the vectors of the messages in line with their texts, whatever has happened."""
        async with self._lock:
            changed: list[tuple[Key, str, str]] = []
            useless = set(keys)
            for message in await self._database.messages(keys):
                text = embedded_text(message.text, message.media_text, message.link_text)
                if message.deleted or not text:
                    continue
                useless.discard(message.key)
                summed = text_sum(text)
                if (message.model, message.text_sum) != (self._embedder.name, summed):
                    changed.append((message.key, summed, text))
            if useless:
                await self._database.remove(sorted(useless))
            if not changed:
                return
            vectors = await self._embedder.embed([text for _, _, text in changed])
            rows = [
                (key, summed, vector)
                for (key, summed, _), vector in zip(changed, vectors, strict=True)
            ]
            await self._database.save(self._embedder.name, rows)
        await self._rate(list(self._profiles.values()), [key for key, _, _ in changed])

    async def _backfill(self) -> None:
        """Messages that came before the service did, or whose event was lost."""
        while True:
            try:
                done = await self._backfill_once()
            except (OSError, asyncpg.PostgresError, asyncpg.InterfaceError) as error:
                log.error("backfill interrupted", exc_info=error)
            else:
                if done:
                    log.info("backfill finished", extra={"messages": done})
            if not await self._runtime.sleep(BACKFILL_SECONDS):
                return

    async def _backfill_once(self) -> int:
        done, before = 0, None
        while not self._runtime.stop.is_set():
            page = await self._database.without_vector(self._embedder.name, before, PAGE)
            if not page:
                break
            await self._refresh([(chat_id, msg_id) for _, chat_id, msg_id in page])
            before = page[-1]
            done += len(page)
            self._runtime.details["backfill"] = done
        self._runtime.details.pop("backfill", None)
        return done

    # Interests

    async def _watch_interests(self) -> None:
        while True:
            try:
                await self._refresh_interests()
            except (OSError, asyncpg.PostgresError, asyncpg.InterfaceError) as error:
                log.error("interests not read", exc_info=error)
            if not await self._runtime.sleep(INTERESTS_SECONDS):
                return

    async def _refresh_interests(self) -> None:
        found = await self._database.interests()
        for gone in self._profiles.keys() - set(found):
            del self._profiles[gone]
        for interest in found:
            if interest in self._profiles or self._runtime.stop.is_set():
                continue
            wanted, unwanted = interest.wanted, interest.unwanted
            texts = [text[:MAX_CHARACTERS] for text in (*wanted, *unwanted)]
            vectors = [vector_text(vector) for vector in await self._embedder.embed(texts)]
            count = len(wanted)
            profile = Profile(interest.name, vectors[:count], vectors[count:])
            # New messages are rated by it from now on, the recent ones below.
            self._profiles[interest] = profile
            try:
                keys = await self._database.recent(self._settings.relevance_days)
                await self._rate([profile], keys)
            except BaseException:
                self._profiles.pop(interest, None)
                raise
            log.info("messages rated", extra={"messages": len(keys)})

    async def _rate(self, profiles: list[Profile], keys: list[Key]) -> None:
        for profile in profiles:
            for start in range(0, len(keys), RATE_PAGE):
                await self._database.rate(profile, keys[start : start + RATE_PAGE])

    # Topics

    async def _on_topics(self, event: Event) -> None:
        period = Period.model_validate(event.payload)
        start: datetime = period.period_from
        end: datetime = period.period_to
        keys, texts, vectors = await self._database.sample(
            start, end, self._settings.topics_max_messages
        )
        clusters = await asyncio.to_thread(build, keys, texts, vectors)
        await self._database.replace_topics(start, end, clusters)
        log.info("topics built", extra={"messages": len(keys), "topics": len(clusters)})


async def _open_pool(runtime: Runtime, settings: EnricherSettings) -> asyncpg.Pool | None:
    """Waits for Postgres and for the tables; None when the service was stopped before."""
    while True:
        try:
            pool = await asyncpg.create_pool(
                settings.database_url.get_secret_value(),
                min_size=1,
                max_size=5,
                command_timeout=300,
            )
        except (OSError, TimeoutError, asyncpg.PostgresError) as error:
            log.warning("waiting for postgres", extra={"code": type(error).__name__})
        else:
            break
        if not await runtime.sleep(3):
            return None
    while not await Database(pool).ready():
        log.info("waiting for the tables")
        if not await runtime.sleep(3):
            await pool.close()
            return None
    return pool


async def main(runtime: Runtime, settings: EnricherSettings) -> None:
    pool = await _open_pool(runtime, settings)
    if pool is None:
        return
    async with pool:
        await Enricher(runtime, settings, Database(pool)).run()
