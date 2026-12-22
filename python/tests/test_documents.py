from chatradar.common.documents import plain_text, tidy
from chatradar.common.events import MAX_TEXT


def test_tidy_joins_blank_lines_and_spaces() -> None:
    assert tidy("  one   two \n\n\n\nthree\0 ") == "one two\n\nthree"


def test_tidy_cuts_to_the_limit_of_the_contract() -> None:
    assert len(tidy("a" * (MAX_TEXT + 5))) == MAX_TEXT


def test_plain_text_in_two_encodings() -> None:
    assert plain_text("счёт в банке".encode()) == "счёт в банке"
    assert plain_text("счёт в банке".encode("cp1251")) == "счёт в банке"
