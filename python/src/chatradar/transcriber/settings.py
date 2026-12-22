from pathlib import Path
from zoneinfo import ZoneInfo

from pydantic import Field, field_validator

from chatradar.common.settings import Settings
from chatradar.transcriber.night import NightWindow


class TranscriberSettings(Settings):
    archive_dir: Path = Path("data/archive")
    timezone: str = "America/Montevideo"
    # A name faster-whisper knows, or a folder with a converted model.
    transcribe_model: str = "large-v3-turbo"
    # cpu, cuda or auto.
    transcribe_device: str = "auto"
    # int8, int8_float16, float16... auto is the fastest one the device can do.
    transcribe_compute_type: str = "auto"
    transcribe_threads: int = Field(default=0, ge=0)
    # Recordings longer than this wait for the night.
    transcribe_day_minutes: int = Field(default=20, ge=0)
    transcribe_night: str = "01:00-07:00"
    # Take turns on the video card with the local model.
    gpu_lock: bool = False

    @property
    def shares_card(self) -> bool:
        """On the CPU there is nothing to take turns on."""
        return self.gpu_lock and self.transcribe_device != "cpu"

    @field_validator("transcribe_night")
    @classmethod
    def _valid_window(cls, value: str) -> str:
        NightWindow.parse(value)
        return value

    @field_validator("timezone")
    @classmethod
    def _known_zone(cls, value: str) -> str:
        try:
            ZoneInfo(value)
        except (KeyError, ValueError, OSError) as error:
            raise ValueError("unknown time zone") from error
        return value
