import asyncio
import json
from collections.abc import Callable
from types import SimpleNamespace

import pytest
from nats.js.errors import (
    BucketNotFoundError,
    KeyNotFoundError,
    KeyWrongLastSequenceError,
    NoStreamResponseError,
)

from chatradar.common.events import Postpone
from chatradar.common.gpu import KEY, GpuLock
from chatradar.common.service import Runtime

TICK = 0.001
NEVER = 3600


class FakeBucket:
    """The key-value bucket of NATS with its rules about revisions."""

    def __init__(self) -> None:
        self.value: bytes | None = None
        self.revision = 0
        self.tries = 0
        self.renewals = 0
        self.down = False
        # The server does its part, but the answer does not arrive.
        self.lose_answer = False

    def write(self, value: bytes | None) -> int:
        self.value = value
        self.revision += 1
        if self.lose_answer:
            self.lose_answer = False
            raise TimeoutError
        return self.revision

    def check(self) -> None:
        if self.down:
            raise NoStreamResponseError

    async def create(self, key: str, value: bytes) -> int:
        assert key == KEY
        self.tries += 1
        self.check()
        if self.value is not None:
            raise KeyWrongLastSequenceError
        return self.write(value)

    async def update(self, key: str, value: bytes, last: int | None = None) -> int:
        self.renewals += 1
        self.check()
        if self.value is None or last != self.revision:
            raise KeyWrongLastSequenceError
        return self.write(value)

    async def delete(self, key: str, last: int | None = None) -> bool:
        self.check()
        if self.value is None or last != self.revision:
            raise KeyWrongLastSequenceError
        self.write(None)
        return True

    async def get(self, key: str) -> SimpleNamespace:
        self.check()
        if self.value is None:
            raise KeyNotFoundError
        return SimpleNamespace(value=self.value, revision=self.revision)


class FakeBus:
    def __init__(self, bucket: FakeBucket, missing: int = 0) -> None:
        self.bucket = bucket
        # How many times the bucket is not there yet.
        self.missing = missing

    async def key_value(self, name: str) -> FakeBucket:
        assert name == "locks"
        if self.missing:
            self.missing -= 1
            raise BucketNotFoundError
        return self.bucket


def make(
    bucket: FakeBucket, *, missing: int = 0, renew: float = NEVER, pause: float = 0
) -> tuple[GpuLock, Runtime]:
    runtime = Runtime("transcriber")
    runtime.bus = FakeBus(bucket, missing)
    lock = GpuLock(
        runtime, True, retry_seconds=TICK, renew_seconds=renew, pause_seconds=pause
    )
    return lock, runtime


async def until(condition: Callable[[], bool]) -> None:
    async with asyncio.timeout(5):
        while not condition():
            await asyncio.sleep(TICK)


def test_taken_and_released() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        lock, _ = make(bucket)
        tokens = set()
        for _ in range(2):
            async with lock.held():
                value = json.loads(bucket.value)
                assert value["owner"] == "transcriber"
                tokens.add(value["token"])
            assert bucket.value is None
        assert len(tokens) == 2

    asyncio.run(scenario())


def test_released_after_an_error() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        lock, _ = make(bucket)
        with pytest.raises(ZeroDivisionError):
            async with lock.held():
                raise ZeroDivisionError
        assert bucket.value is None

    asyncio.run(scenario())


def test_waits_for_the_other_holder() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        bucket.write(b"agent")
        lock, _ = make(bucket)
        entered = asyncio.Event()

        async def work() -> None:
            async with lock.held():
                entered.set()

        working = asyncio.create_task(work())
        await until(lambda: bucket.tries >= 3)
        assert not entered.is_set() and bucket.value == b"agent"
        bucket.write(None)
        await working
        assert entered.is_set() and bucket.value is None

    asyncio.run(scenario())


def test_lets_the_others_go_first_after_a_release() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        lock, runtime = make(bucket, pause=NEVER)
        async with lock.held():
            pass

        async def again() -> None:
            async with lock.held():
                raise AssertionError("too early")

        working = asyncio.create_task(again())
        await asyncio.sleep(TICK * 5)
        runtime.stop.set()
        with pytest.raises(Postpone):
            await working
        assert bucket.tries == 1

    asyncio.run(scenario())


def test_waits_for_the_bucket() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        lock, _ = make(bucket, missing=2)
        async with lock.held():
            assert bucket.value is not None

    asyncio.run(scenario())


def test_stop_while_waiting() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        bucket.write(b"agent")
        lock, runtime = make(bucket)

        async def work() -> None:
            async with lock.held():
                raise AssertionError("the card is not free")

        working = asyncio.create_task(work())
        await until(lambda: bucket.tries >= 1)
        runtime.stop.set()
        with pytest.raises(Postpone) as pause:
            await working
        assert pause.value.seconds == 1
        assert bucket.value == b"agent"

    asyncio.run(scenario())


def test_lost_answers_do_not_lose_the_lock() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        bucket.lose_answer = True
        lock, _ = make(bucket, renew=TICK)
        async with lock.held():
            assert bucket.tries == 1
            bucket.lose_answer = True
            await until(lambda: not bucket.lose_answer)
            seen = bucket.renewals
            await until(lambda: bucket.renewals >= seen + 2)
        assert bucket.value is None

    asyncio.run(scenario())


def test_renewed_while_held() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        lock, _ = make(bucket, renew=TICK)
        async with lock.held():
            first = bucket.revision
            await until(lambda: bucket.revision >= first + 3)
        assert bucket.value is None
        seen = bucket.renewals
        await asyncio.sleep(TICK * 5)
        assert bucket.renewals == seen

    asyncio.run(scenario())


def test_work_goes_on_without_nats() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        lock, _ = make(bucket, renew=TICK)
        async with lock.held():
            bucket.down = True
            seen = bucket.renewals
            await until(lambda: bucket.renewals >= seen + 2)
            bucket.down = False
            revision = bucket.revision
            await until(lambda: bucket.revision > revision)
            bucket.down = True
        # Nothing could be deleted, and nothing was raised.
        assert bucket.value is not None

    asyncio.run(scenario())


@pytest.mark.parametrize("renew", [TICK, NEVER])
def test_a_lost_lock_is_left_to_its_new_holder(renew: float) -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        lock, _ = make(bucket, renew=renew)
        async with lock.held():
            bucket.write(b"agent")
            if renew == TICK:
                seen = bucket.renewals
                await until(lambda: bucket.renewals > seen)
        assert bucket.value == b"agent"

    asyncio.run(scenario())


def test_cancelled_work_leaves_the_key_to_its_ttl() -> None:
    async def scenario() -> None:
        bucket = FakeBucket()
        lock, _ = make(bucket)

        async def work() -> None:
            async with lock.held():
                await asyncio.Event().wait()

        working = asyncio.create_task(work())
        await until(lambda: bucket.value is not None)
        working.cancel()
        with pytest.raises(asyncio.CancelledError):
            await working
        assert bucket.value is not None

    asyncio.run(scenario())


def test_switched_off_it_does_not_touch_nats() -> None:
    async def scenario() -> None:
        # A runtime without a bus.
        async with GpuLock(Runtime("vision"), False).held():
            pass

    asyncio.run(scenario())
