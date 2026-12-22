from datetime import datetime
from zoneinfo import ZoneInfo

import pytest

from chatradar.transcriber.night import NightWindow
from chatradar.transcriber.whisper import hinted_language

ZONE = ZoneInfo("America/Montevideo")


def at(hour: int, minute: int = 0) -> datetime:
    return datetime(2026, 12, 20, hour, minute, tzinfo=ZONE)


def test_window_inside_a_day() -> None:
    window = NightWindow.parse("01:00-07:00")
    assert window.contains(at(1)) and window.contains(at(6, 59))
    assert not window.contains(at(7)) and not window.contains(at(0, 59))
    assert window.seconds_until(at(3)) == 0
    assert window.seconds_until(at(0, 30)) == 30 * 60
    assert window.seconds_until(at(7)) == 18 * 3600


def test_window_over_midnight() -> None:
    window = NightWindow.parse("23:00-06:30")
    assert window.contains(at(23)) and window.contains(at(2))
    assert not window.contains(at(6, 30))
    assert window.seconds_until(at(22)) == 3600


def test_wait_when_the_clocks_change() -> None:
    # In Madrid the night to 2026-03-29 has no hour between 2 and 3.
    evening = datetime(2026, 3, 28, 20, tzinfo=ZoneInfo("Europe/Madrid"))
    assert NightWindow.parse("04:00-07:00").seconds_until(evening) == 7 * 3600


def test_equal_ends_mean_always() -> None:
    assert NightWindow.parse("00:00-00:00").contains(at(15))


@pytest.mark.parametrize("text", ["", "1-7", "25:00-07:00", "01:00"])
def test_wrong_windows(text: str) -> None:
    with pytest.raises(ValueError):
        NightWindow.parse(text)


def test_language_hints() -> None:
    assert hinted_language("RU ") == "ru"
    assert hinted_language("") is None
    assert hinted_language("ru,es") is None
