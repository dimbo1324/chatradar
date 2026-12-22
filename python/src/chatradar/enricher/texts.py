"""What is embedded for a message."""

import hashlib
from collections.abc import Iterator

MIN_CHARACTERS = 15
MAX_CHARACTERS = 6000
# One batch of the model: small, so that a question of the owner does not wait behind it for long.
BATCH_TEXTS = 16
BATCH_CHARACTERS = 12_000


def embedded_text(text: str, media_text: str, link_text: str) -> str:
    """Empty when there is too little to compare. The words of the author come first."""
    parts = (part.strip() for part in (text, media_text, link_text))
    whole = "\n".join(part for part in parts if part)[:MAX_CHARACTERS]
    return whole if len(whole) >= MIN_CHARACTERS else ""


def text_sum(text: str) -> str:
    return hashlib.md5(text.encode(), usedforsecurity=False).hexdigest()


def batches(texts: list[str]) -> Iterator[list[str]]:
    batch: list[str] = []
    size = 0
    for text in texts:
        if batch and (len(batch) >= BATCH_TEXTS or size + len(text) > BATCH_CHARACTERS):
            yield batch
            batch, size = [], 0
        batch.append(text)
        size += len(text)
    if batch:
        yield batch
