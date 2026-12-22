"""The embedding model."""

import asyncio
import logging

from chatradar.enricher.settings import EnricherSettings
from chatradar.enricher.texts import batches

log = logging.getLogger(__name__)

DIMENSIONS = 1024

Vector = list[float]


class Embedder:
    def __init__(self, settings: EnricherSettings) -> None:
        self._settings = settings
        self._model = None
        # The lock is fair: between two batches of the archive the question of the owner gets in.
        self._lock = asyncio.Lock()

    @property
    def name(self) -> str:
        return self._settings.embed_model

    @property
    def ready(self) -> bool:
        return self._model is not None

    async def load(self) -> None:
        """The first time the model is downloaded, about 2.3 GB."""
        self._model = await asyncio.to_thread(self._load)
        log.info("model loaded", extra={"model": self.name})

    def _load(self):
        import torch
        from sentence_transformers import SentenceTransformer

        if self._settings.embed_threads:
            torch.set_num_threads(self._settings.embed_threads)
        model = SentenceTransformer(self._settings.embed_model, device=self._settings.embed_device)
        model.max_seq_length = self._settings.embed_max_tokens
        if len(self._encode(model, ["check"])[0]) != DIMENSIONS:
            raise ValueError("the model does not give 1024 numbers")
        return model

    @staticmethod
    def _encode(model, texts: list[str]) -> list[Vector]:
        found = model.encode(
            texts,
            batch_size=len(texts),
            normalize_embeddings=True,
            convert_to_numpy=True,
            show_progress_bar=False,
        )
        return found.tolist()

    async def embed(self, texts: list[str]) -> list[Vector]:
        vectors: list[Vector] = []
        for batch in batches(texts):
            async with self._lock:
                vectors += await asyncio.to_thread(self._encode, self._model, batch)
        return vectors
