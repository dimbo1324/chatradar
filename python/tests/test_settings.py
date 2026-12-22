from pathlib import Path

import pytest

from chatradar.common.settings import Settings, SettingsError


class Example(Settings):
    token: str
    limit: int = 3


def test_value_from_the_environment_and_from_a_file(tmp_path: Path) -> None:
    secret = tmp_path / "token"
    secret.write_text("invented\n", encoding="utf-8")
    settings = Example.load({"CHATRADAR_TOKEN_FILE": str(secret), "CHATRADAR_LIMIT": "7"})
    assert (settings.token, settings.limit, settings.log_level) == ("invented", 7, "info")


def test_empty_variable_means_the_default() -> None:
    assert Example.load({"CHATRADAR_TOKEN": "x", "CHATRADAR_LIMIT": ""}).limit == 3


def test_error_names_the_variables_but_not_the_values() -> None:
    with pytest.raises(SettingsError) as caught:
        Example.load({"CHATRADAR_LIMIT": "invented-value"})
    assert "CHATRADAR_TOKEN" in str(caught.value) and "CHATRADAR_LIMIT" in str(caught.value)
    assert "invented-value" not in str(caught.value)
