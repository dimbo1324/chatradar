from pathlib import Path

from pydantic import Field

from chatradar.common.settings import Settings


class VisionSettings(Settings):
    archive_dir: Path = Path("data/archive")
    # Languages of Tesseract; their data must be installed.
    ocr_langs: str = Field(default="rus+spa+eng", pattern=r"^[a-z_]+(\+[a-z_]+)*$")
    ocr_timeout: int = Field(default=60, ge=1)
    vision_max_mb: int = Field(default=25, ge=1)
    # An OpenAI-compatible server, with /v1 at the end. Empty: pictures are not described.
    local_llm_base_url: str = ""
    local_llm_model: str = ""
    local_llm_timeout: int = Field(default=180, ge=1)
    # Take turns on the video card with the transcriber and the agent.
    gpu_lock: bool = False
