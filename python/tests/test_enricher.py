import pytest

from chatradar.enricher.database import vector_text
from chatradar.enricher.keywords import group_keywords, terms
from chatradar.enricher.relevance import Interest, score
from chatradar.enricher.texts import MAX_CHARACTERS, batches, embedded_text, text_sum
from chatradar.enricher.topics import cluster_size


def test_embedded_text() -> None:
    assert embedded_text("коротко", "", "") == ""
    assert embedded_text(" the message ", "", "its page") == "the message\nits page"
    assert len(embedded_text("a" * 9000, "b", "")) == MAX_CHARACTERS


def test_sum_is_md5() -> None:
    assert text_sum("") == "d41d8cd98f00b204e9800998ecf8427e"


def test_batches_are_small() -> None:
    assert [len(batch) for batch in batches(["a"] * 40)] == [16, 16, 8]
    assert [len(batch) for batch in batches(["a" * 7000] * 3)] == [1, 1, 1]
    assert list(batches([])) == []


@pytest.mark.parametrize(
    ("wanted", "unwanted", "expected"),
    [
        (None, None, 0.0),
        (None, 0.9, 0.0),
        (0.7, None, 0.7),
        (0.7, 0.6, 0.7),
        (0.6, 0.7, 0.5),
        (0.2, 0.9, 0.0),
        (-0.1, None, 0.0),
    ],
)
def test_score(wanted: float | None, unwanted: float | None, expected: float) -> None:
    assert score(wanted, unwanted) == pytest.approx(expected)


def test_interest_without_empty_examples() -> None:
    interest = Interest("name", "", ("an example", " "), ("",))
    assert (interest.wanted, interest.unwanted) == (["an example"], [])


def test_vector_text() -> None:
    assert vector_text([0.5, -0.25, 0.0000001]) == "[0.5,-0.25,1e-07]"


def test_terms() -> None:
    assert terms("Открыть счёт и не платить https://example.org/счёт @someone 2026") == [
        "открыть",
        "счёт",
        "платить",
        "открыть счёт",
        "счёт платить",
    ]
    assert terms("the bank and the visa") == ["bank", "visa"]


def test_keywords_tell_the_groups_apart() -> None:
    visas = ["residence visa today", "a residence visa costs money", "visa residence money"]
    cats = ["black cats sleep", "cats like money", "black cats jump"]
    first, second = group_keywords([visas, cats])
    assert "visa" in " ".join(first[:2]) and "cats" in " ".join(second[:2])
    assert group_keywords([["one two", "three four"]]) == [[]]


def test_topics_grow_with_the_period() -> None:
    assert cluster_size(20) == 4
    assert cluster_size(10_000) == 25
