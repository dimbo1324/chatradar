"""How close a message is to an interest of the owner."""

from typing import NamedTuple


class Interest(NamedTuple):
    name: str
    description: str
    positive: tuple[str, ...]
    negative: tuple[str, ...]

    @property
    def wanted(self) -> list[str]:
        """The texts that show what the owner looks for."""
        return [text for text in (self.description, *self.positive) if text.strip()]

    @property
    def unwanted(self) -> list[str]:
        return [text for text in self.negative if text.strip()]


class Profile(NamedTuple):
    """An interest as vectors, written the way pgvector reads them."""

    name: str
    wanted: list[str]
    unwanted: list[str]


def score(wanted: float | None, unwanted: float | None) -> float:
    """From the greatest cosines with the wanted and the unwanted examples, between 0 and 1.

    An unwanted example counts only when it is nearer than the wanted ones; then the difference is
    taken off.
    """
    if wanted is None:
        return 0.0
    if unwanted is not None and unwanted > wanted:
        wanted -= unwanted - wanted
    return min(1.0, max(0.0, wanted))
