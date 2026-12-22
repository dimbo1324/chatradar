"""Files named by an event. The path comes from outside, so it must stay inside the archive."""

from pathlib import Path, PurePosixPath


class PathError(Exception):
    def __init__(self, code: str) -> None:
        super().__init__(code)
        self.code = code


def archive_file(root: Path, relative: str) -> Path:
    """The file, or PathError: `bad_path` or `missing_file`."""
    path = PurePosixPath(relative)
    if not relative or "\\" in relative or ":" in relative or "\0" in relative:
        raise PathError("bad_path")
    if path.is_absolute() or ".." in path.parts:
        raise PathError("bad_path")
    base = root.resolve()
    # resolve() follows the links, so a link that leads out is refused as well.
    found = (base / path).resolve()
    if not found.is_relative_to(base):
        raise PathError("bad_path")
    if not found.is_file():
        raise PathError("missing_file")
    return found
