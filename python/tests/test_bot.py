import asyncio
from pathlib import Path
from zoneinfo import ZoneInfo

import pytest

from chatradar.bot import views
from chatradar.bot.commands import (
    edited_item,
    interest_edit,
    login_code,
    period_and_target,
    phone_number,
    query_and_period,
    settings_change,
)
from chatradar.bot.confirm import Confirmations
from chatradar.bot.journal import Post, PostJournal
from chatradar.bot.lookup import find_chats
from chatradar.bot.settings import BotSettings
from chatradar.common.http import ApiError
from chatradar.common.settings import SettingsError

ZONE = ZoneInfo("America/Montevideo")
REQUIRED = {"CHATRADAR_BOT_TOKEN": "invented", "CHATRADAR_INTERNAL_TOKEN": "invented"}


def test_owner_ids() -> None:
    settings = BotSettings.load({**REQUIRED, "CHATRADAR_OWNER_IDS": "11, 22,"})
    assert settings.owner_ids == {11, 22}


@pytest.mark.parametrize("ids", ["", ",", "11, someone"])
def test_wrong_owner_ids(ids: str) -> None:
    with pytest.raises(SettingsError):
        BotSettings.load({**REQUIRED, "CHATRADAR_OWNER_IDS": ids})


def test_search_words() -> None:
    assert query_and_period("счёт в банке | прошлый месяц") == ("счёт в банке", "прошлый месяц")
    assert query_and_period("счёт в банке") == ("счёт в банке", "")
    assert query_and_period("") == ("", "")


def test_digest_words() -> None:
    assert period_and_target("прошлая неделя @example_channel") == (
        "прошлая неделя",
        "@example_channel",
    )
    assert period_and_target("-1001234567890") == ("", "-1001234567890")
    assert period_and_target("2026-10-01..2026-10-15") == ("2026-10-01..2026-10-15", "")


def test_interest_words() -> None:
    assert interest_edit("визы: сроки - и цены") == ("describe", "визы", "сроки - и цены")
    assert interest_edit("визы + пример: такой") == ("positive", "визы", "пример: такой")
    assert interest_edit("что-то - пример") == ("negative", "что-то", "пример")
    assert interest_edit("визы") is None


def test_settings_words() -> None:
    assert settings_change("target @example") == {"digest_target": "@example"}
    assert settings_change("mode auto") == {"digest_mode": "auto"}
    assert settings_change("top 7") == {"digest_top_n": 7}
    assert settings_change("tags банки, визы") == {"digest_tags": ["банки", "визы"]}
    assert settings_change("tags -") == {"digest_tags": []}
    for words in ("top 99", "mode x", "target x", "other 1", "tags"):
        assert settings_change(words) is None


def test_login_words() -> None:
    assert login_code("1 2-3.4_5") == "12345"
    assert login_code("my code is 1 2 3 4 5") == ""
    assert login_code("12") == ""
    assert phone_number("+598 (99) 000-000") == "+59899000000"
    assert phone_number("hello") == ""


def test_edited_item() -> None:
    assert edited_item("Title\nfirst\nsecond\n") == ("Title", "first\nsecond")
    assert edited_item("only text") == ("only text", "")


def test_confirmation_works_once_and_for_a_minute() -> None:
    now = 100.0
    waiting = Confirmations(lambda: now)

    async def first() -> str:
        return "first"

    async def second() -> str:
        return "second"

    one, two = waiting.add(first, second)
    action = waiting.take(two)
    assert action is not None and asyncio.run(action()) == "second"
    assert waiting.take(one) is None and waiting.take(two) is None
    [late] = waiting.add(first)
    now += 60
    assert waiting.take(late) is None


def test_journal_of_posts(tmp_path: Path) -> None:
    journal = PostJournal(tmp_path / "bot")
    assert journal.load(5) == Post()
    journal.save(5, Post(event_id="x", sent=[10, 11], in_doubt=True))
    assert journal.load(5) == Post(event_id="x", sent=[10, 11], in_doubt=True)
    (tmp_path / "bot" / "digest-5.json").write_text("{", encoding="utf-8")
    with pytest.raises(ValueError):
        journal.load(5)


def test_finding_chats() -> None:
    chats = [
        {"title": "Банки", "username": "example_banks", "ref": "@example_banks"},
        {"title": "Банки и визы", "username": "", "ref": "https://t.me/+invented"},
    ]
    assert find_chats(chats, "банки") == chats[:1]
    assert find_chats(chats, "@Example_banks") == chats[:1]
    assert find_chats(chats, "банк") == chats
    assert find_chats(chats, "кошки") == []


def test_texts_from_outside_are_escaped() -> None:
    hit = {"chat_title": "<b>", "date": "2025-12-20T15:04:05.123456789Z", "snippet": "a <i> b"}
    page = views.search_page("<x>", 0, 10, {"hits": [{**hit, "link": "", "copies": 2}]}, ZONE)
    assert "<b>&lt;x&gt;</b>" in page and "a &lt;i&gt; b" in page
    assert "&lt;b&gt;, 20.12.2025 · копий: 2" in page
    digest = {"title": "<t>", "items": [{"title": "a&b", "text": "<c>", "links": None}]}
    assert views.digest_post(digest) == "<b>&lt;t&gt;</b>\n\n<b>1. a&amp;b</b>\n&lt;c&gt;"


def test_the_password_is_not_asked_for() -> None:
    text = views.login_step({"step": "password_needed", "problem": "", "wait_seconds": 0})
    assert "hdctl telegram login" in text


def test_errors() -> None:
    assert views.error_text(ApiError("not_found", "чат не найден", 404)) == "Чат не найден"
    assert "не отвечает" in views.error_text(ApiError("unavailable"))


def test_status() -> None:
    assert "Очереди" in views.status({}, ZONE)
    body = {
        "services": [{"name": "vision", "alive": False, "at": "2025-12-20T15:04:05Z"}],
        "queues": [
            {"name": "media.voice", "pending": 3, "failed": 0},
            {"name": "events", "pending": 0, "failed": 2},
        ],
        "messages": 12345,
    }
    text = views.status(body, ZONE)
    assert "🔴 vision — был на связи 20.12.2025" in text
    assert "<b>Очереди:</b> голосовые: 3" in text
    assert "<b>Ошибки:</b> сбои сервисов: 2" in text
    assert "12\u202f345" in text
