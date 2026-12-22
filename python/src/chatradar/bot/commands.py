"""What the owner types after a command, taken apart."""

import re
from typing import Literal, NamedTuple

_TARGET = re.compile(r"@[A-Za-z]\w{3,}|-100\d+")
_INTEREST = re.compile(r"(.+?)(?:\s*(:)\s+|\s+([+-])\s+)(.+)", re.DOTALL)


def query_and_period(text: str) -> tuple[str, str]:
    """`счёт в банке | прошлый месяц`."""
    query, _, period = text.rpartition("|")
    if not query.strip():
        return text.strip(" |"), ""
    return query.strip(), period.strip()


def period_and_target(text: str) -> tuple[str, str]:
    """`прошлая неделя @channel`: the channel may stand anywhere and may be left out."""
    words = text.split()
    target = next((word for word in words if _TARGET.fullmatch(word)), "")
    return " ".join(word for word in words if word != target), target


class InterestEdit(NamedTuple):
    action: Literal["describe", "positive", "negative"]
    name: str
    text: str


def interest_edit(text: str) -> InterestEdit | None:
    """`имя: описание`, `имя + похожее сообщение`, `имя - непохожее сообщение`."""
    match = _INTEREST.fullmatch(text.strip())
    if not match:
        return None
    action = "describe" if match[2] else "positive" if match[3] == "+" else "negative"
    return InterestEdit(action, match[1].strip(), match[4].strip())


def settings_change(text: str) -> dict[str, object] | None:
    """The body for PATCH /v1/settings, or None when the words are not understood."""
    name, _, value = text.strip().partition(" ")
    value = value.strip()
    if name == "target" and (value == "-" or _TARGET.fullmatch(value)):
        return {"digest_target": "" if value == "-" else value}
    if name == "mode" and value in ("manual", "auto"):
        return {"digest_mode": value}
    if name == "top" and value.isdecimal() and 1 <= int(value) <= 20:
        return {"digest_top_n": int(value)}
    if name == "tags" and value:
        tags = [] if value == "-" else [tag.strip() for tag in value.split(",") if tag.strip()]
        return {"digest_tags": tags}
    return None


def login_code(text: str) -> str:
    """The digits of `1 2 3 4 5` or `1-2-3-4-5`; empty when there are other things in the text."""
    if not re.fullmatch(r"[\d\s.,_-]+", text):
        return ""
    digits = re.sub(r"\D", "", text)
    return digits if 4 <= len(digits) <= 8 else ""


def phone_number(text: str) -> str:
    """`+598 99 123 456` without the separators; empty when it is not a number."""
    digits = re.sub(r"[\s().-]", "", text)
    return digits if re.fullmatch(r"\+?\d{7,15}", digits) else ""


def edited_item(text: str) -> tuple[str, str]:
    """The first line is the title, the rest is the text."""
    title, _, rest = text.strip().partition("\n")
    return title.strip(), rest.strip()
