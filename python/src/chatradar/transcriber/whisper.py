"""The model. It is loaded with the first recording and stays in memory.

When the video card is shared, it stays in the ordinary memory between the recordings.
"""

import logging
import re
from pathlib import Path

from chatradar.common.events import MAX_TEXT
from chatradar.transcriber.settings import TranscriberSettings

log = logging.getLogger(__name__)


class UnreadableAudio(Exception):
    """The file holds no sound that can be decoded."""


def hinted_language(hint: str) -> str | None:
    """One language is a hint; an empty text or a list means: find out."""
    hint = hint.strip().lower()
    return hint if re.fullmatch(r"[a-z]{2}", hint) else None


class Whisper:
    def __init__(self, settings: TranscriberSettings) -> None:
        self._settings = settings
        self._model = None

    @property
    def name(self) -> str:
        return f"faster-whisper/{Path(self._settings.transcribe_model).name}"

    def _load(self):
        from faster_whisper import WhisperModel

        if self._model is None:
            settings = self._settings
            self._model = WhisperModel(
                settings.transcribe_model,
                device=settings.transcribe_device,
                compute_type=settings.transcribe_compute_type,
                cpu_threads=settings.transcribe_threads,
            )
            log.info("model loaded", extra={"model": self.name})
        elif self._settings.shares_card:
            # Back from where `_free_card` has put it.
            self._model.model.load_model()
        return self._model

    def _free_card(self) -> None:
        if self._model is None:
            return
        # The model of CTranslate2 inside the one of faster-whisper.
        inner = self._model.model
        try:
            inner.unload_model(to_cpu=True)
            # It refuses silently when it is still busy.
            freed = inner.device != "cuda" or not inner.model_is_loaded
        except Exception as error:
            log.warning("model not moved", extra={"code": type(error).__name__})
            freed = False
        if not freed:
            # The card has to be free: the next recording loads the model from the disk.
            log.warning("model dropped", extra={"model": self.name})
            self._model = None

    def transcribe(self, path: Path, language: str | None) -> str:
        """Blocks for as long as the recording needs. Leaves a shared video card free."""
        try:
            return self._transcribe(path, language)
        finally:
            # Here and not in the caller: this thread goes on when the caller is cancelled.
            if self._settings.shares_card:
                self._free_card()

    def _transcribe(self, path: Path, language: str | None) -> str:
        # A dependency of faster-whisper, which decodes the files with it.
        from av.error import FFmpegError

        model = self._load()
        parts: list[str] = []
        size = 0
        try:
            segments, _ = model.transcribe(str(path), language=language, vad_filter=True)
            # The work is done while the segments are read.
            for segment in segments:
                parts.append(segment.text.strip())
                size += len(parts[-1]) + 1
                if size >= MAX_TEXT:
                    break
        except (FFmpegError, IndexError) as error:
            # IndexError: a file without a sound track.
            raise UnreadableAudio from error
        return " ".join(part for part in parts if part)[:MAX_TEXT]
