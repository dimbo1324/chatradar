"""HTML of the Bot API: escaping, links and cutting a long text into messages."""

import html
import re

LIMIT = 4096
_MAX_URL = 1000

_TOKEN = re.compile(r"<[^<>]+>|&[#\w]+;|\s|[^<&\s]+|[<&]")
_TAG = re.compile(r"<(/?)([a-z][a-z0-9-]*)[^<>]*>")
_BOLD = re.compile(r"\*\*(.+?)\*\*")
_CITATION = re.compile(r"\[(\d{1,3})\]")

# Tags that are open at some place, with their attributes.
Tags = tuple[str, ...]


def esc(text: object) -> str:
    return html.escape(str(text), quote=False)


def cut(text: str, limit: int) -> str:
    text = " ".join(text.split())
    return text if len(text) <= limit else text[: limit - 1].rstrip() + "…"


def link(url: str, label: str) -> str:
    """The label is plain text. An address that is not of the web gives only the label."""
    if not url.startswith(("https://", "http://")) or len(url) > _MAX_URL:
        return esc(label)
    return f'<a href="{html.escape(url)}">{esc(label)}</a>'


def answer_html(answer: str, links: list[str]) -> str:
    """The answer of the model: `**bold**` and `[1]`, which becomes a link to the first source."""

    def cited(match: re.Match[str]) -> str:
        number = int(match[1])
        if not 0 < number <= len(links):
            return match[0]
        return link(links[number - 1], match[0])

    return _CITATION.sub(cited, _BOLD.sub(r"<b>\1</b>", esc(answer)))


def width(text: str) -> int:
    """Telegram counts UTF-16 units: an emoji is two."""
    return len(text.encode("utf-16-le", "surrogatepass")) // 2


def _after(tags: Tags, token: str) -> Tags:
    tag = _TAG.fullmatch(token)
    if not tag:
        return tags
    if not tag[1]:
        return (*tags, token)
    if tags and (last := _TAG.fullmatch(tags[-1])) and last[2] == tag[2]:
        return tags[:-1]
    return tags


def _closing(tags: Tags) -> str:
    return "".join(f"</{tag[2]}>" for text in reversed(tags) if (tag := _TAG.fullmatch(text)))


def _head(word: str, room: int) -> str:
    """The beginning of a word that fits into the room; at least one character."""
    end = 0
    while end < len(word) and room >= (step := width(word[end])):
        room -= step
        end += 1
    return word[: max(1, end)]


def split_html(text: str, limit: int = LIMIT) -> list[str]:
    """Messages of at most `limit` UTF-16 units, the tags counted too.

    A cut is made at a line break if there is one in the last two thirds of the message, otherwise
    at a space. Tags open at the cut are closed there and opened again in the next message.
    """
    tokens = _TOKEN.findall(text)
    parts: list[str] = []
    start = 0
    tags: Tags = ()
    while start < len(tokens):
        prefix = width("".join(tags))
        size, index, now = prefix, start, tags
        line = space = None
        while index < len(tokens):
            token = tokens[index]
            after = _after(now, token)
            if size + width(token) + width(_closing(after)) > limit:
                break
            size, index, now = size + width(token), index + 1, after
            if token == "\n" and size > limit / 3:
                line = index, now
            elif token.isspace():
                space = index, now
        if index < len(tokens):
            if line or space:
                index, now = line or space
            elif index == start:
                # Nothing fits: a very long word. A tag as long as that is dropped.
                word = tokens[start]
                if _TAG.fullmatch(word) or word.startswith("&"):
                    del tokens[start]
                    continue
                head = _head(word, limit - prefix - width(_closing(tags)))
                if head == word:
                    raise ValueError("the limit is too small")
                tokens[start : start + 1] = [head, word[len(head) :]]
                continue
        part = "".join(tags) + "".join(tokens[start:index]).strip() + _closing(now)
        if _TAG.sub("", part).strip():
            parts.append(part)
        start, tags = index, now
    return parts
