"""The text of a page. Called through `run_isolated`: the bytes come from a stranger."""

import re
from typing import NamedTuple

from chatradar.common.documents import pdf_text, tidy
from chatradar.common.isolated import ParseError

_LANG = re.compile(rb"<html\b[^>]*?\slang\s*=\s*[\"']?([a-zA-Z]{2})\b", re.IGNORECASE)

HTML_TYPES = ("text/html", "application/xhtml+xml")
PDF_TYPE = "application/pdf"
PLAIN_TYPE = "text/plain"


class Page(NamedTuple):
    title: str
    text: str
    lang: str = ""


def is_readable(content_type: str) -> bool:
    return content_type in (*HTML_TYPES, PDF_TYPE, PLAIN_TYPE)


def declared_language(html: bytes) -> str:
    match = _LANG.search(html[:4096])
    return match[1].decode().lower() if match else ""


def html_page(html: bytes) -> Page:
    import trafilatura

    text = trafilatura.extract(html, include_comments=False, include_tables=True) or ""
    metadata = trafilatura.extract_metadata(html)
    title = (metadata.title if metadata else None) or ""
    page = Page(tidy(title)[:300], tidy(text), declared_language(html))
    if not page.text and not page.title:
        raise ParseError("no_text")
    return page


def pdf_page(data: bytes) -> Page:
    title, text = pdf_text(data)
    if not text:
        raise ParseError("no_text")
    return Page(title, text)
