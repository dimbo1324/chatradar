import re

import pytest

from chatradar.bot.markup import answer_html, cut, esc, link, split_html, width


def visible(parts: list[str]) -> str:
    return re.sub(r"\s+|<[^>]+>", "", "".join(parts))


def test_short_text_is_one_message() -> None:
    assert split_html("<b>title</b>\ntext") == ["<b>title</b>\ntext"]
    assert split_html("") == [] and split_html(" \n ") == []


def test_cut_prefers_the_end_of_a_line() -> None:
    assert split_html("one two three\nfour five", 20) == ["one two three", "four five"]
    assert split_html("one two three four", 10) == ["one two", "three four"]


def test_open_tags_are_closed_and_opened_again() -> None:
    parts = split_html('<a href="https://example.org/">one two</a> three', 40)
    assert parts == [
        '<a href="https://example.org/">one</a>',
        '<a href="https://example.org/">two</a>',
        "three",
    ]


def test_long_word_is_cut() -> None:
    assert split_html("<b>abcdefghij</b>", 12) == ["<b>abcde</b>", "<b>fghij</b>"]


def test_entities_are_not_cut() -> None:
    parts = split_html("&amp;" * 10, 12)
    assert parts == ["&amp;&amp;"] * 5


def test_emoji_counts_as_two() -> None:
    assert width("я") == 1 and width("🙂") == 2
    assert split_html("🙂" * 5, 4) == ["🙂🙂", "🙂🙂", "🙂"]


@pytest.mark.parametrize("limit", [30, 64, 100, 333])
def test_nothing_is_lost(limit: int) -> None:
    text = "\n".join(
        f"<b>{n}. заголовок &lt;{n}&gt;</b>\n<i>слова 🙂 и <u>ещё</u> слова</i>" for n in range(40)
    )
    parts = split_html(text, limit)
    assert visible(parts) == visible([text])
    for part in parts:
        assert width(part) <= limit
        names = re.findall(r"<(/?)(\w+)>", part)
        opened = [name for closing, name in names if not closing]
        closed = [name for closing, name in names if closing]
        assert sorted(opened) == sorted(closed)


def test_links_are_escaped() -> None:
    assert link("https://example.org/?a=1&b=\"", "<x>") == (
        '<a href="https://example.org/?a=1&amp;b=&quot;">&lt;x&gt;</a>'
    )
    assert link("javascript:alert(1)", "x") == "x"
    assert link("", "x") == "x"


def test_answer() -> None:
    links = ["https://t.me/example/1", ""]
    assert answer_html("**Да** & <нет> [1][2][3]", links) == (
        '<b>Да</b> &amp; &lt;нет&gt; <a href="https://t.me/example/1">[1]</a>[2][3]'
    )


def test_cut_and_escape() -> None:
    assert cut("one  two\nthree", 8) == "one two…"
    assert esc('a < "b"') == 'a &lt; "b"'
