"""The model. It is loaded with the first recording and stays in memory."""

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
        return self._model

    def transcribe(self, path: Path, language: str | None) -> str:
        """Blocks for as long as the recording needs."""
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
