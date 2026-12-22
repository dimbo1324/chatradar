import pytest

from chatradar.common.settings import SettingsError
from chatradar.vision.describe import DescribeError, build_request, read_answer
from chatradar.vision.kinds import file_kind
from chatradar.vision.picture import is_little
from chatradar.vision.settings import VisionSettings


@pytest.mark.parametrize(
    ("media_type", "mime", "name", "kind"),
    [
        ("photo", "", "", "picture"),
        ("document", "image/png", "", "picture"),
        ("document", "application/pdf", "x.bin", "pdf"),
        ("document", "application/octet-stream", "Договор.DOCX", "docx"),
        ("document", "text/plain; charset=utf-8", "", "text"),
        ("document", "application/zip", "archive.zip", None),
        ("document", "image/svg+xml", "drawing.svg", None),
    ],
)
def test_kinds(media_type: str, mime: str, name: str, kind: str | None) -> None:
    assert file_kind(media_type, mime, name) == kind


def test_little_text_counts_letters_and_digits() -> None:
    assert is_little("-- | __ ..." * 20)
    assert not is_little("Объявление о встрече соседей в среду, 14 января, в 19:00")


def test_request_holds_the_picture() -> None:
    content = build_request("model", b"jpeg")["messages"][1]["content"]
    assert content[1]["image_url"]["url"] == "data:image/jpeg;base64,anBlZw=="


def test_answer_without_the_thoughts() -> None:
    body = {"choices": [{"message": {"content": "<think>hm</think>\nНа картинке карта."}}]}
    assert read_answer(body) == "На картинке карта."
    with pytest.raises(DescribeError):
        read_answer({"error": "invented"})


def test_languages_are_checked() -> None:
    with pytest.raises(SettingsError):
        VisionSettings.load({"CHATRADAR_OCR_LANGS": "rus --psm 0"})
