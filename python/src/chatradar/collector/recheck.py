"""What the archive missed: edits, deletions and messages found by comparing it with the chat."""

from collections.abc import Mapping
from typing import NamedTuple

from chatradar.collector.archive import Known


class Differences(NamedTuple):
    deleted: list[int]
    edited: list[int]
    missing: list[int]


def compare(
    known: Mapping[int, Known], found: Mapping[int, str], oldest_id: int, newest_id: int
) -> Differences:
    """`found` are the texts of all messages of the period that are in the chat now.

    Only the messages from oldest_id to newest_id are the archive's: the older ones are not fetched
    yet and the newer ones came while the chat was read.
    """
    if not found:
        # Rather a chat that shows nothing for a moment than one emptied to the last message.
        return Differences([], [], [])
    ours = {key: value for key, value in known.items() if oldest_id <= key <= newest_id}
    return Differences(
        sorted(key for key, value in ours.items() if key not in found and not value.deleted),
        sorted(key for key, value in ours.items() if key in found and found[key] != value.text),
        sorted(key for key in found if oldest_id <= key <= newest_id and key not in known),
    )
