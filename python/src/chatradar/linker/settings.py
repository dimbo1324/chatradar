from pydantic import Field

from chatradar.common.settings import Settings


class LinkerSettings(Settings):
    linker_workers: int = Field(default=3, ge=1, le=16)
    linker_max_mb: float = Field(default=5, gt=0)
    # Of one request, seconds.
    linker_timeout: float = Field(default=15, gt=0)
    # The least pause between two requests to one host, seconds.
    linker_host_interval: float = Field(default=2, ge=0)
