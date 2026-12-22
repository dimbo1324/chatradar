"""The hours in which long recordings are transcribed."""

import re
from datetime import datetime, time, timedelta
from typing import NamedTuple, Self

_WINDOW = re.compile(r"(\d{1,2}):(\d{2})\s*-\s*(\d{1,2}):(\d{2})")


class NightWindow(NamedTuple):
    start: time
    end: time

    @classmethod
    def parse(cls, text: str) -> Self:
        """`01:00-07:00`; the end may be on the next day. Equal ends mean the whole day."""
        match = _WINDOW.fullmatch(text.strip())
        if not match:
            raise ValueError("a window looks like 01:00-07:00")
        hours = [int(part) for part in match.groups()]
        return cls(time(hours[0], hours[1]), time(hours[2], hours[3]))

    def contains(self, moment: datetime) -> bool:
        now = moment.time()
        if self.start == self.end:
            return True
        if self.start < self.end:
            return self.start <= now < self.end
        return now >= self.start or now < self.end

    def seconds_until(self, moment: datetime) -> float:
        """How long to wait for the window to open; 0 inside it. The moment has a time zone."""
        if self.contains(moment):
            return 0
        opening = moment.replace(
            hour=self.start.hour, minute=self.start.minute, second=0, microsecond=0
        )
        if opening <= moment:
            opening += timedelta(days=1)
        # Through timestamps, or the night the clocks change would be an hour wrong.
        return opening.timestamp() - moment.timestamp()
