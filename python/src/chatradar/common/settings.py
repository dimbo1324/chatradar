"""Settings from the environment: `CHATRADAR_<FIELD>`, or `CHATRADAR_<FIELD>_FILE` with a path."""

import os
from collections.abc import Mapping
from pathlib import Path
from typing import Self

from pydantic import BaseModel, ConfigDict, ValidationError

PREFIX = "CHATRADAR_"


class SettingsError(Exception):
    """Names the wrong variables, never their values."""


def read_variable(name: str, environ: Mapping[str, str]) -> str | None:
    """The value of a variable; an empty one counts as not set."""
    value = environ.get(name, "").strip()
    if value:
        return value
    path = environ.get(name + "_FILE", "").strip()
    if not path:
        return None
    try:
        return Path(path).read_text(encoding="utf-8").strip() or None
    except (OSError, ValueError) as error:
        raise SettingsError(f"the file of {name}_FILE cannot be read") from error


class Settings(BaseModel):
    """The variables of every service; a service adds its own fields."""

    model_config = ConfigDict(frozen=True)

    log_level: str = "info"
    nats_url: str = "nats://localhost:4222"

    @classmethod
    def load(cls, environ: Mapping[str, str] | None = None) -> Self:
        source = os.environ if environ is None else environ
        values = {}
        for field in cls.model_fields:
            value = read_variable(PREFIX + field.upper(), source)
            if value is not None:
                values[field] = value
        try:
            return cls.model_validate(values)
        except ValidationError as error:
            wrong = sorted({PREFIX + str(item["loc"][0]).upper() for item in error.errors()})
            raise SettingsError("missing or wrong: " + ", ".join(wrong)) from None
