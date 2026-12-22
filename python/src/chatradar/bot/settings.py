from pathlib import Path
from zoneinfo import ZoneInfo

from pydantic import SecretStr, field_validator

from chatradar.common.settings import Settings


class BotSettings(Settings):
    bot_token: SecretStr
    # Numbers separated by commas. Nobody else gets an answer.
    owner_ids: frozenset[int]
    internal_token: SecretStr
    control_api_url: str = "http://localhost:8080"
    agent_url: str = "http://localhost:8090"
    timezone: str = "America/Montevideo"
    # What has been posted already. It must outlive the container.
    bot_state_dir: Path = Path("data/bot")

    @field_validator("owner_ids", mode="before")
    @classmethod
    def _split(cls, value: object) -> object:
        if not isinstance(value, str):
            return value
        ids = [part.strip() for part in value.split(",") if part.strip()]
        if not ids:
            raise ValueError("no owner")
        return ids

    @field_validator("timezone")
    @classmethod
    def _known_zone(cls, value: str) -> str:
        try:
            ZoneInfo(value)
        except (KeyError, ValueError, OSError) as error:
            raise ValueError("unknown time zone") from error
        return value
