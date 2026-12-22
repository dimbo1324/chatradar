"""What has been posted of every digest. A post cannot be taken back, so it is noted before and
after each message: after a crash the bot knows whether the last one is in doubt."""

import json
import os
from pathlib import Path

from pydantic import BaseModel


class Post(BaseModel):
    # The event that started the sending.
    event_id: str = ""
    sent: list[int] = []
    # A message was being sent and its fate is not known.
    in_doubt: bool = False
    # All parts are out.
    complete: bool = False


class PostJournal:
    def __init__(self, folder: Path) -> None:
        self._folder = folder

    def _path(self, digest_id: int) -> Path:
        return self._folder / f"digest-{digest_id}.json"

    def load(self, digest_id: int) -> Post:
        """Raises ValueError when the file is damaged: better not to post than to post twice."""
        try:
            return Post.model_validate_json(self._path(digest_id).read_bytes())
        except FileNotFoundError:
            return Post()

    def save(self, digest_id: int, post: Post) -> None:
        self._folder.mkdir(parents=True, exist_ok=True)
        path = self._path(digest_id)
        temporary = path.with_suffix(".tmp")
        with temporary.open("w", encoding="utf-8") as file:
            json.dump(post.model_dump(), file)
            file.flush()
            os.fsync(file.fileno())
        os.replace(temporary, path)
