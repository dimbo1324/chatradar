"""What the owner may write to name a chat."""

import re
from typing import Literal, NamedTuple

_HOST = re.compile(r"^(?:https?://)?(?:www\.)?(?:t\.me|telegram\.me|telegram\.dog)/", re.IGNORECASE)
_USERNAME = re.compile(r"[A-Za-z][A-Za-z0-9_]{3,31}")
_INVITE = re.compile(r"(?:\+|joinchat/)([A-Za-z0-9_-]{8,})")
_PRIVATE = re.compile(r"c/(\d+)(?:/.*)?")
_CHANNEL_MARK = 1_000_000_000_000


class Ref(NamedTuple):
    kind: Literal["username", "invite", "id"]
    value: str


def channel_marked_id(channel_id: int) -> int:
    return -(_CHANNEL_MARK + channel_id)


def parse_ref(text: str) -> Ref:
    """Understands `@name`, `name`, a link to a chat or a message, an invitation, a marked id."""
    text = text.strip()
    if re.fullmatch(r"-?\d+", text):
        return Ref("id", text)
    rest = _HOST.sub("", text).split("?")[0].strip("/")
    if match := _INVITE.fullmatch(rest):
        return Ref("invite", match[1])
    if match := _PRIVATE.fullmatch(rest):
        return Ref("id", str(channel_marked_id(int(match[1]))))
    # t.me/s/name is the web preview of a channel, t.me/name/123 a message.
    name = rest.removeprefix("s/").split("/")[0].removeprefix("@")
    if _USERNAME.fullmatch(name):
        return Ref("username", name)
    raise ValueError("not a reference to a chat")


def message_link(chat_id: int, username: str | None, msg_id: int) -> str | None:
    if username and chat_id < 0:
        return f"https://t.me/{username}/{msg_id}"
    if chat_id < -_CHANNEL_MARK:
        return f"https://t.me/c/{-chat_id - _CHANNEL_MARK}/{msg_id}"
    return None
