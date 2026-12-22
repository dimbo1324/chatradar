from datetime import datetime
from pathlib import Path
from types import SimpleNamespace
from zoneinfo import ZoneInfo

import pytest

from chatradar.transcriber.night import NightWindow
from chatradar.transcriber.settings import TranscriberSettings
from chatradar.transcriber.whisper import UnreadableAudio, Whisper, hinted_language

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


class FakeModel:
    """The part of a CTranslate2 model that moves it between the card and the ordinary memory."""

    def __init__(self, *, busy: bool = False) -> None:
        self.device = "cuda"
        self.model_is_loaded = True
        self.busy = busy

    def load_model(self) -> None:
        self.model_is_loaded = True

    def unload_model(self, to_cpu: bool = False) -> None:
        assert to_cpu
        if not self.busy:
            self.model_is_loaded = False


def whisper_with(model: FakeModel, monkeypatch: pytest.MonkeyPatch, **settings: object) -> Whisper:
    whisper = Whisper(TranscriberSettings(**settings))
    whisper._model = SimpleNamespace(model=model)

    def unreadable(path: Path, language: str | None) -> str:
        raise UnreadableAudio

    monkeypatch.setattr(whisper, "_transcribe", unreadable)
    return whisper


def test_a_shared_card_is_freed_after_an_error(monkeypatch: pytest.MonkeyPatch) -> None:
    model = FakeModel()
    whisper = whisper_with(model, monkeypatch, gpu_lock=True)
    with pytest.raises(UnreadableAudio):
        whisper.transcribe(Path("a.ogg"), None)
    assert not model.model_is_loaded and whisper._model is not None


def test_a_model_that_does_not_move_is_dropped(monkeypatch: pytest.MonkeyPatch) -> None:
    whisper = whisper_with(FakeModel(busy=True), monkeypatch, gpu_lock=True)
    with pytest.raises(UnreadableAudio):
        whisper.transcribe(Path("a.ogg"), None)
    assert whisper._model is None


@pytest.mark.parametrize("settings", [{}, {"gpu_lock": True, "transcribe_device": "cpu"}])
def test_the_model_stays_when_the_card_is_not_shared(
    settings: dict[str, object], monkeypatch: pytest.MonkeyPatch
) -> None:
    model = FakeModel()
    whisper = whisper_with(model, monkeypatch, **settings)
    with pytest.raises(UnreadableAudio):
        whisper.transcribe(Path("a.ogg"), None)
    assert model.model_is_loaded


def test_the_lock_is_off_by_default() -> None:
    assert not TranscriberSettings.load({}).gpu_lock
    assert TranscriberSettings.load({"CHATRADAR_GPU_LOCK": "true"}).gpu_lock
