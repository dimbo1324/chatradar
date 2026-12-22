"""The queries of the enricher."""

import json
from datetime import datetime
from typing import Any, NamedTuple

from chatradar.enricher.relevance import Interest, Profile, score
from chatradar.enricher.texts import MIN_CHARACTERS

Key = tuple[int, int]


class Stored(NamedTuple):
    """A message with what is known about its vector."""

    key: Key
    text: str
    media_text: str
    link_text: str
    deleted: bool
    model: str | None
    text_sum: str | None


class Cluster(NamedTuple):
    label: str
    keywords: list[str]
    # Closeness to the centre of the cluster.
    members: dict[Key, float]


def vector_text(vector: list[float]) -> str:
    """`[0.1,0.2]`, as pgvector reads it."""
    return "[" + ",".join(f"{number:.6g}" for number in vector) + "]"


def _columns(keys: list[Key]) -> tuple[list[int], list[int]]:
    return [chat_id for chat_id, _ in keys], [msg_id for _, msg_id in keys]


class Database:
    def __init__(self, pool: Any) -> None:
        self._pool = pool

    async def ready(self) -> bool:
        """The migrations are run by control-api."""
        return bool(
            await self._pool.fetchval(
                "SELECT to_regclass('message_topics') IS NOT NULL"
                " AND to_regclass('embeddings') IS NOT NULL"
            )
        )

    async def messages(self, keys: list[Key]) -> list[Stored]:
        rows = await self._pool.fetch(
            """
            SELECT m.chat_id, m.msg_id, m.text, m.media_text, m.link_text,
                m.deleted_at IS NOT NULL AS deleted, e.model, e.text_sum
            FROM unnest($1::bigint[], $2::bigint[]) AS k (chat_id, msg_id)
            JOIN messages m USING (chat_id, msg_id)
            LEFT JOIN embeddings e USING (chat_id, msg_id)
            """,
            *_columns(keys),
        )
        return [
            Stored(
                (row["chat_id"], row["msg_id"]),
                row["text"],
                row["media_text"],
                row["link_text"],
                row["deleted"],
                row["model"],
                row["text_sum"],
            )
            for row in rows
        ]

    async def remove(self, keys: list[Key]) -> None:
        async with self._pool.acquire() as connection, connection.transaction():
            for table in ("embeddings", "relevance", "message_topics"):
                await connection.execute(
                    f"""
                    DELETE FROM {table} t
                    USING unnest($1::bigint[], $2::bigint[]) AS k (chat_id, msg_id)
                    WHERE t.chat_id = k.chat_id AND t.msg_id = k.msg_id
                    """,
                    *_columns(keys),
                )

    async def save(self, model: str, rows: list[tuple[Key, str, list[float]]]) -> None:
        """Key, sum of the text and vector. A message deleted meanwhile gets none."""
        await self._pool.executemany(
            """
            INSERT INTO embeddings (chat_id, msg_id, model, text_sum, vec)
            SELECT $1::bigint, $2::bigint, $3::text, $4::text, $5::text::halfvec
            WHERE EXISTS (
                SELECT FROM messages WHERE chat_id = $1 AND msg_id = $2 AND deleted_at IS NULL
            )
            ON CONFLICT (chat_id, msg_id) DO UPDATE
            SET model = excluded.model, text_sum = excluded.text_sum, vec = excluded.vec
            """,
            [(*key, model, summed, vector_text(vector)) for key, summed, vector in rows],
        )

    async def without_vector(
        self, model: str, before: tuple[datetime, int, int] | None, limit: int
    ) -> list[tuple[datetime, int, int]]:
        """Date and key of messages to embed, from new to old, after the last ones of the page
        before. Some may turn out too short."""
        conditions = "" if before is None else "AND (m.date, m.chat_id, m.msg_id) < ($4, $5, $6)"
        rows = await self._pool.fetch(
            f"""
            SELECT m.date, m.chat_id, m.msg_id
            FROM messages m LEFT JOIN embeddings e USING (chat_id, msg_id)
            WHERE m.deleted_at IS NULL AND (e.model IS NULL OR e.model <> $1)
                AND length(m.text) + length(m.media_text) + length(m.link_text) >= $3
                {conditions}
            ORDER BY m.date DESC, m.chat_id DESC, m.msg_id DESC
            LIMIT $2
            """,
            model,
            limit,
            # The parts are joined with up to two line breaks, which count as well.
            MIN_CHARACTERS - 2,
            *(before or ()),
        )
        return [(row["date"], row["chat_id"], row["msg_id"]) for row in rows]

    # Relevance

    async def interests(self) -> list[Interest]:
        rows = await self._pool.fetch(
            "SELECT name, description, positive, negative FROM interests ORDER BY name"
        )
        return [
            Interest(
                row["name"], row["description"], tuple(row["positive"]), tuple(row["negative"])
            )
            for row in rows
        ]

    async def recent(self, days: int) -> list[Key]:
        rows = await self._pool.fetch(
            """
            SELECT chat_id, msg_id FROM embeddings JOIN messages USING (chat_id, msg_id)
            WHERE date > now() - make_interval(days => $1)
            """,
            days,
        )
        return [(row["chat_id"], row["msg_id"]) for row in rows]

    async def rate(self, profile: Profile, keys: list[Key]) -> None:
        rows = await self._pool.fetch(
            """
            WITH wanted AS MATERIALIZED (SELECT v::halfvec AS vec FROM unnest($3::text[]) AS v),
                unwanted AS MATERIALIZED (SELECT v::halfvec AS vec FROM unnest($4::text[]) AS v)
            SELECT e.chat_id, e.msg_id,
                (SELECT max(1 - (e.vec <=> w.vec)) FROM wanted w) AS near,
                (SELECT max(1 - (e.vec <=> u.vec)) FROM unwanted u) AS far
            FROM unnest($1::bigint[], $2::bigint[]) AS k (chat_id, msg_id)
            JOIN embeddings e USING (chat_id, msg_id)
            ORDER BY e.chat_id, e.msg_id
            """,
            *_columns(keys),
            profile.wanted,
            profile.unwanted,
        )
        # The interest may have been deleted a moment ago.
        await self._pool.execute(
            """
            INSERT INTO relevance (chat_id, msg_id, interest, score)
            SELECT chat_id, msg_id, $3::text, score
            FROM unnest($1::bigint[], $2::bigint[], $4::real[]) AS s (chat_id, msg_id, score)
            WHERE EXISTS (SELECT FROM interests WHERE name = $3::text)
            ON CONFLICT (chat_id, msg_id, interest) DO UPDATE SET score = excluded.score
            """,
            [row["chat_id"] for row in rows],
            [row["msg_id"] for row in rows],
            profile.name,
            [score(row["near"], row["far"]) for row in rows],
        )

    # Topics

    async def sample(
        self, start: datetime, end: datetime, limit: int
    ) -> tuple[list[Key], list[str], Any]:
        """Keys, texts and a matrix of vectors. Copies are left out: one post sent to ten chats is
        not a topic."""
        import numpy as np

        keys: list[Key] = []
        texts: list[str] = []
        vectors = []
        async with self._pool.acquire() as connection, connection.transaction(readonly=True):
            # Sorted by a hash: a random sample, but the same one next time.
            cursor = connection.cursor(
                """
                SELECT m.chat_id, m.msg_id, left(m.text || ' ' || m.media_text, 1000) AS text,
                    e.vec::text AS vec
                FROM messages m JOIN embeddings e USING (chat_id, msg_id)
                WHERE m.date >= $1 AND m.date < $2 AND m.deleted_at IS NULL
                    AND NOT EXISTS (
                        SELECT FROM duplicates d
                        WHERE d.chat_id = m.chat_id AND d.msg_id = m.msg_id
                    )
                ORDER BY md5(m.chat_id::text || ':' || m.msg_id::text)
                LIMIT $3
                """,
                start,
                end,
                limit,
                prefetch=200,
            )
            async for row in cursor:
                keys.append((row["chat_id"], row["msg_id"]))
                texts.append(row["text"])
                vectors.append(np.array(json.loads(row["vec"]), dtype=np.float32))
        return keys, texts, np.array(vectors, dtype=np.float32)

    async def replace_topics(self, start: datetime, end: datetime, clusters: list[Cluster]) -> None:
        async with self._pool.acquire() as connection, connection.transaction():
            await connection.execute(
                "DELETE FROM topics WHERE period_from = $1 AND period_to = $2", start, end
            )
            for cluster in clusters:
                topic_id = await connection.fetchval(
                    """
                    INSERT INTO topics (period_from, period_to, label, keywords, size)
                    VALUES ($1, $2, $3, $4, $5) RETURNING id
                    """,
                    start,
                    end,
                    cluster.label,
                    cluster.keywords,
                    len(cluster.members),
                )
                await connection.copy_records_to_table(
                    "message_topics",
                    columns=["topic_id", "chat_id", "msg_id", "score"],
                    records=[(topic_id, *key, near) for key, near in cluster.members.items()],
                )
