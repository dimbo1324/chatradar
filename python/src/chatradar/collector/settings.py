from pathlib import Path
from zoneinfo import ZoneInfo

from pydantic import Field, SecretStr, field_validator

from chatradar.common.settings import Settings


class CollectorSettings(Settings):
    tg_api_id: int
    tg_api_hash: SecretStr
    tg_session: Path = Path("data/telegram.session")
    internal_token: SecretStr
    control_api_url: str = "http://localhost:8080"
    archive_dir: Path = Path("data/archive")
    timezone: str = "America/Montevideo"

    # The least pause between two requests to Telegram, seconds.
    tg_pause: float = Field(default=1.0, ge=0.2)
    archive_part_mb: int = Field(default=20, ge=1)
    recheck_days: int = Field(default=7, ge=1)
    # The hour of the daily recheck, local time.
    recheck_hour: int = Field(default=4, ge=0, le=23)
    media_types: str = "voice,video_note,photo,document,audio"
    media_max_mb: int = Field(default=20, ge=0)
    # Media are not downloaded when the disk has less room than this.
    media_min_free_gb: float = 5

    @field_validator("timezone")
    @classmethod
    def _known_zone(cls, value: str) -> str:
        try:
            ZoneInfo(value)
        except (KeyError, ValueError, OSError) as error:
            raise ValueError("unknown time zone") from error
        return value

    @property
    def state_dir(self) -> Path:
        """The collector's own notes lie beside the session."""
        return self.tg_session.parent / "collector"
