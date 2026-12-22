"""Finding a chat by what the owner has typed."""

from typing import Any


def find_chats(chats: list[dict[str, Any]], words: str) -> list[dict[str, Any]]:
    """The chat of that name or, without one, the chats with these words in the title."""
    wanted = words.casefold().strip().removeprefix("@")

    def names(chat: dict[str, Any]) -> set[str]:
        values = (chat.get("title"), chat.get("username"), chat.get("ref"))
        return {str(value).casefold().removeprefix("@") for value in values if value}

    exact = [chat for chat in chats if wanted in names(chat)]
    return exact or [chat for chat in chats if wanted in str(chat.get("title") or "").casefold()]
