from pathlib import Path

import pytest

from chatradar.common.paths import PathError, archive_file


def test_file_inside_the_archive(tmp_path: Path) -> None:
    file = tmp_path / "chat_-100" / "media" / "1.jpg"
    file.parent.mkdir(parents=True)
    file.write_bytes(b"x")
    assert archive_file(tmp_path, "chat_-100/media/1.jpg") == file.resolve()


@pytest.mark.parametrize("path", ["", "../x", "a/../../x", "/etc/passwd", "C:/x", "a\\b", "a\0b"])
def test_path_that_leads_out_is_refused(tmp_path: Path, path: str) -> None:
    with pytest.raises(PathError) as caught:
        archive_file(tmp_path, path)
    assert caught.value.code == "bad_path"


def test_missing_file(tmp_path: Path) -> None:
    with pytest.raises(PathError) as caught:
        archive_file(tmp_path, "chat/1.jpg")
    assert caught.value.code == "missing_file"
