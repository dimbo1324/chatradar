from pathlib import Path
from types import SimpleNamespace

import pytest

from chatradar.collector.archive import Known
from chatradar.collector.mapper import hidden_urls, reaction_counts, reply_and_topic
from chatradar.collector.media import MediaQueue, MediaRule, media_name
from chatradar.collector.recheck import compare
from chatradar.collector.records import Record, media_info, message_record
from chatradar.collector.refs import message_link, parse_ref


@pytest.mark.parametrize(
    ("text", "expected"),
    [
        ("@example_group", ("username", "example_group")),
        ("example_group", ("username", "example_group")),
        ("https://t.me/example_group/123?single", ("username", "example_group")),
        ("t.me/s/example_group", ("username", "example_group")),
        ("https://t.me/+AbCdEfGh1234", ("invite", "AbCdEfGh1234")),
        ("https://t.me/joinchat/AbCdEfGh1234", ("invite", "AbCdEfGh1234")),
        ("https://t.me/c/1234567890/55", ("id", "-1001234567890")),
        ("-1001234567890", ("id", "-1001234567890")),
    ],
)
def test_references(text: str, expected: tuple[str, str]) -> None:
    assert parse_ref(text) == expected


@pytest.mark.parametrize("text", ["", "@", "https://example.org/x", "имя", "a b"])
def test_not_references(text: str) -> None:
    with pytest.raises(ValueError):
        parse_ref(text)


def test_links_of_messages() -> None:
    assert message_link(-1001234567890, "example", 5) == "https://t.me/example/5"
    assert message_link(-1001234567890, None, 5) == "https://t.me/c/1234567890/5"
    assert message_link(-12345, None, 5) is None


def test_forum_topic_is_not_an_answer() -> None:
    def header(reply: int, top: int | None, forum: bool) -> SimpleNamespace:
        return SimpleNamespace(reply_to_msg_id=reply, reply_to_top_id=top, forum_topic=forum)

    assert reply_and_topic(None) == (None, None)
    assert reply_and_topic(header(5, None, False)) == (5, None)
    assert reply_and_topic(header(5, None, True)) == (None, 5)
    assert reply_and_topic(header(9, 5, True)) == (9, 5)


def test_reactions() -> None:
    def item(emoji: str | None, count: int) -> SimpleNamespace:
        return SimpleNamespace(reaction=SimpleNamespace(emoticon=emoji), count=count)

    results = SimpleNamespace(results=[item("👎", 2), item("👍", 12), item(None, 1)])
    assert reaction_counts(results) == {"total": 15, "top": [["👍", 12], ["👎", 2], ["custom", 1]]}
    assert reaction_counts(None) is None


def test_hidden_urls_are_only_those_behind_words() -> None:
    class MessageEntityTextUrl(SimpleNamespace):
        pass

    entity = MessageEntityTextUrl(url="https://example.org/")
    assert hidden_urls([entity, SimpleNamespace(offset=1), entity]) == ["https://example.org/"]


def known(text: str, deleted: bool = False) -> Known:
    return Known("2026-12-01T00:00:00Z", text, "", deleted)


def test_compare() -> None:
    ours = {3: known("a"), 4: known("b"), 5: known("c"), 6: known("d", True), 9: known("new")}
    found = {2: "older", 4: "b", 5: "changed", 7: "missed", 9: "newer"}
    assert compare(ours, found, oldest_id=3, newest_id=8) == ([3], [5], [7])


def test_empty_chat_does_not_mean_that_all_was_deleted() -> None:
    assert compare({1: known("a")}, {}, 1, 5) == ([], [], [])


def with_media(msg_id: int, kind: str, size: int, month: str = "2026-11") -> Record:
    return message_record(
        chat_id=-5,
        msg_id=msg_id,
        date=f"{month}-10T00:00:00Z",
        fetched_at="2026-12-01T00:00:00Z",
        media=media_info(kind, size=size),
    )


def test_media_queue_gives_the_newest_first(tmp_path: Path) -> None:
    queue = MediaQueue(tmp_path / "queue.sqlite3")
    rule = MediaRule(frozenset({"voice"}), 100)
    records = [
        with_media(1, "voice", 10),
        with_media(2, "voice", 101),
        with_media(3, "video", 10),
        with_media(4, "voice", 10, "2026-12"),
    ]
    queue.add(records, rule)
    queue.add(records, rule)
    assert len(queue) == 2
    item = queue.next([-5])
    assert item is not None and (item.msg_id, item.month) == (4, "2026-12")
    assert queue.failed(item)
    item = queue.next([-5])
    assert item is not None and item.msg_id == 1
    queue.done(item)
    assert queue.next([-5]) is None
    assert queue.next([]) is None
    queue.close()


def test_media_names() -> None:
    assert media_name("2026-11", 5, ".JPG") == "media/2026-11/5.jpg"
    assert media_name("2026-11", 5, "../x") == "media/2026-11/5.bin"
    assert media_name("2026-11", 5, None) == "media/2026-11/5.bin"
