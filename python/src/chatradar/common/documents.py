"""The text of PDF, DOCX and plain files. Call these through `run_isolated`."""

from io import BytesIO

from chatradar.common.events import MAX_TEXT
from chatradar.common.isolated import ParseError

MAX_PAGES = 30


def tidy(text: str) -> str:
    """Trims the lines, joins runs of blank ones, drops NUL, which Postgres refuses."""
    lines: list[str] = []
    for line in text.replace("\0", "").splitlines():
        line = " ".join(line.split())
        if line or (lines and lines[-1]):
            lines.append(line)
    return "\n".join(lines).strip()[:MAX_TEXT]


def pdf_text(data: bytes) -> tuple[str, str]:
    """Title and text of the first pages."""
    from pypdf import PdfReader

    reader = PdfReader(BytesIO(data))
    if reader.is_encrypted and not reader.decrypt(""):
        raise ParseError("encrypted")
    parts: list[str] = []
    size = 0
    for number, page in enumerate(reader.pages):
        if number >= MAX_PAGES or size >= MAX_TEXT:
            break
        parts.append(page.extract_text() or "")
        size += len(parts[-1])
    title = reader.metadata.title if reader.metadata else None
    return tidy(str(title or ""))[:300], tidy("\n".join(parts))


def docx_text(data: bytes) -> str:
    from docx import Document

    document = Document(BytesIO(data))
    parts = [paragraph.text for paragraph in document.paragraphs]
    for table in document.tables:
        parts += [" | ".join(cell.text for cell in row.cells) for row in table.rows]
    return tidy("\n".join(parts))


def plain_text(data: bytes) -> str:
    for encoding in ("utf-8-sig", "cp1251"):
        try:
            return tidy(data.decode(encoding))
        except UnicodeDecodeError:
            continue
    return tidy(data.decode("latin-1"))
