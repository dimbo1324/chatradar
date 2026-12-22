"""Names of the folders and files of the archive."""

import re
import unicodedata
from pathlib import Path

STATE_FILE = "state.json"
LOCK_FILE = "_homedeck.lock"
UNROUTED_FILE = "_unrouted_deletes.jsonl"
MEDIA_DIR = "media"
MAX_PART = 999

_PART = re.compile(r"(\d{4}-(?:0[1-9]|1[0-2]))_(\d{3})", re.ASCII)
_RUSSIAN = dict(
    zip(
        "абвгдежзийклмнопрстуфхцчшщъыьэюя",
        "a b v g d e zh z i i k l m n o p r s t u f kh ts ch sh shch - y - e yu ya".split(),
        strict=True,
    )
)
_LATIN = (
    _RUSSIAN
    | {"ъ": "", "ь": ""}
    | {"ё": "yo", "і": "i", "ї": "yi", "є": "ye", "ґ": "g", "ў": "u"}
    | {"ß": "ss", "ø": "o", "ł": "l", "æ": "ae", "œ": "oe", "đ": "d", "þ": "th", "ð": "d"}
)


def slugify(name: str) -> str:
    lower = unicodedata.normalize("NFC", name).lower()
    latin = "".join(_LATIN.get(character, character) for character in lower)
    plain = unicodedata.normalize("NFKD", latin).encode("ascii", "ignore").decode()
    return re.sub(r"[^a-z0-9-]+", "_", plain)[:40].strip("_-") or "chat"


def chat_folder_name(title: str, chat_id: int) -> str:
    return f"{slugify(title)}_{chat_id}"


def part_key(month: str, number: int) -> str:
    if not 1 <= number <= MAX_PART:
        raise ValueError("a month cannot have so many parts")
    return f"{month}_{number:03d}"


def parse_part_key(key: str) -> tuple[str, int] | None:
    match = _PART.fullmatch(key)
    if not match or match[2] == "000":
        return None
    return match[1], int(match[2])


def part_path(folder: Path, key: str) -> Path:
    return folder / f"{key}.jsonl"


def list_parts(folder: Path, month: str | None = None) -> list[str]:
    """The keys of the parts on the disk, oldest first."""
    if not folder.is_dir():
        return []
    keys = []
    for entry in folder.iterdir():
        parsed = parse_part_key(entry.stem) if entry.suffix == ".jsonl" else None
        if parsed and month in (None, parsed[0]) and entry.is_file() and not entry.is_symlink():
            keys.append(entry.stem)
    return sorted(keys)


def chat_folders(root: Path) -> list[Path]:
    if not root.is_dir():
        return []
    return sorted(
        entry
        for entry in root.iterdir()
        if entry.name[0] not in "_." and entry.is_dir() and not entry.is_symlink()
    )
