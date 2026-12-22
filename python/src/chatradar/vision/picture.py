"""Pictures: OCR and a small copy for the model. Call these through `run_isolated`."""

import re
from io import BytesIO

from chatradar.common.documents import tidy
from chatradar.common.isolated import ParseError

MAX_PIXELS = 50_000_000
OCR_SIDE = 3000
MODEL_SIDE = 1024
# Fewer letters and digits than this is noise or a caption: the picture itself matters more.
LITTLE_TEXT = 40


def is_little(text: str) -> bool:
    return len(re.findall(r"[^\W_]", text)) < LITTLE_TEXT


def _open(data: bytes, side: int):
    from PIL import Image, ImageOps

    # The size is known before the pixels are decoded.
    image = Image.open(BytesIO(data))
    if image.width * image.height > MAX_PIXELS:
        raise ParseError("too_large")
    image = ImageOps.exif_transpose(image)
    if image.mode in ("RGBA", "LA", "P", "PA"):
        # Text on a transparent background would turn black on black.
        image = image.convert("RGBA")
        paper = Image.new("RGBA", image.size, "white")
        image = Image.alpha_composite(paper, image)
    image = image.convert("RGB")
    image.thumbnail((side, side))
    return image


def picture_text(data: bytes, languages: str, timeout: int) -> str:
    import pytesseract

    image = _open(data, OCR_SIDE)
    try:
        return tidy(pytesseract.image_to_string(image, lang=languages, timeout=timeout))
    except pytesseract.TesseractNotFoundError:
        raise ParseError("no_tesseract") from None
    except pytesseract.TesseractError:
        raise ParseError("ocr_failed") from None
    except RuntimeError:
        # pytesseract has no class of its own for the timeout.
        raise ParseError("timeout") from None


def small_jpeg(data: bytes) -> bytes:
    out = BytesIO()
    _open(data, MODEL_SIDE).save(out, format="JPEG", quality=85)
    return out.getvalue()
