import json

import pytest

from chatradar.common.events import Event


def test_envelope_has_exactly_the_keys_of_the_contract() -> None:
    event = Event.create("linker", "enrich.link", {"url_hash": "abc", "title": "Счёт"}, "id-1")
    body = json.loads(event.encode())
    assert list(body) == ["v", "id", "type", "ts", "source", "payload"]
    assert (body["v"], body["id"], body["type"]) == (1, "id-1", "enrich.link")
    assert body["ts"].endswith("Z") and "." not in body["ts"]
    assert body["payload"] == {"url_hash": "abc", "title": "Счёт"}


def test_envelope_survives_a_round_trip() -> None:
    event = Event.create("indexer", "msg.ingested", {"chat_id": -100, "msg_ids": [1, 2]})
    again = Event.decode(event.encode(), attempt=3)
    assert (again.id, again.payload, again.attempt) == (event.id, event.payload, 3)


@pytest.mark.parametrize("data", [b"", b"[]", b'{"v":1}', b"\xff"])
def test_what_is_not_an_envelope_is_a_value_error(data: bytes) -> None:
    with pytest.raises(ValueError):
        Event.decode(data)
