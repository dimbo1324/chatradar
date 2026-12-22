from pydantic import Field, SecretStr

from chatradar.common.settings import Settings


class EnricherSettings(Settings):
    database_url: SecretStr
    # A name on Hugging Face or a folder. It must give 1024 numbers: so wide is the column.
    embed_model: str = "BAAI/bge-m3"
    embed_device: str = "cpu"
    # 0: as many as PyTorch decides.
    embed_threads: int = Field(default=0, ge=0)
    embed_max_tokens: int = Field(default=1024, ge=64, le=8192)
    # Messages of so many days are rated again when an interest changes.
    relevance_days: int = Field(default=30, ge=1)
    # A longer period is clustered over a sample.
    topics_max_messages: int = Field(default=10_000, ge=100)
