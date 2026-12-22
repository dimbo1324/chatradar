import json
from pathlib import Path

import pytest

from chatradar.collector.archive import ChatArchive, in_order, split_parts
from chatradar.collector.files import ArchiveLock, ArchiveLocked
from chatradar.collector.journal import commit_month, finish_commits
from chatradar.collector.layout import (
    list_parts,
    parse_part_key,
    part_key,
    part_path,
    slugify,
)
from chatradar.collector.records import (
    Line,
    Record,
    delete_record,
    edit_record,
    encode_line,
    message_record,
    normal_date,
    parse_record,
)
from chatradar.collector.state import ChatState, Chunk, load_state

CHAT = -1001234567890
LIMIT = 1024 * 1024


def message(msg_id: int, date: str = "2026-11-30T15:04:05Z", text: str = "invented") -> Record:
    return message_record(
        chat_id=CHAT, msg_id=msg_id, date=date, fetched_at="2026-11-30T15:04:09Z", text=text
    )


def ids(archive: ChatArchive, key: str) -> list[int]:
    lines = part_path(archive.folder, key).read_text(encoding="utf-8").splitlines()
    return [json.loads(line)["msg_id"] for line in lines]


def opened(root: Path, limit: int = LIMIT) -> ChatArchive:
    return ChatArchive.open(root, CHAT, "Пример группы", "example_group", limit)


def test_message_line_is_the_example_of_the_format() -> None:
    record = message_record(
        chat_id=CHAT,
        msg_id=4821,
        date="2026-11-30T15:04:05Z",
        fetched_at="2026-11-30T15:04:09Z",
        sender_id=555000111,
        text="Does any bank open an account without residency?",
        reply_to=4810,
        link="https://t.me/c/1234567890/4821",
    )
    assert encode_line(record).decode() == (
        '{"v":1,"kind":"message","source":"telegram","chat_id":-1001234567890,"msg_id":4821,'
        '"date":"2026-11-30T15:04:05Z","edit_date":null,"fetched_at":"2026-11-30T15:04:09Z",'
        '"sender_id":555000111,"sender_name":null,"sender_username":null,'
        '"text":"Does any bank open an account without residency?","reply_to_msg_id":4810,'
        '"topic_id":null,"grouped_id":null,"forwarded":false,"service":null,'
        '"link":"https://t.me/c/1234567890/4821","media":null}\n'
    )


def test_optional_keys_come_last() -> None:
    record = message_record(
        chat_id=CHAT,
        msg_id=1,
        date="2026-11-30T15:04:05Z",
        fetched_at="2026-11-30T15:04:05Z",
        views=0,
        forwards=2,
        reactions={"total": 1, "top": [["👍", 1]]},
        urls=["https://example.org/"],
    )
    assert list(record)[-5:] == ["media", "views", "forwards", "reactions", "urls"]


def test_escapes() -> None:
    line = encode_line(message(1, text="я/\\\"\u007f\u2028\u2029\u0085\n\t\x00\x1f"))
    assert '"text":"я/\\\\\\"\u007f\\u2028\\u2029\\u0085\\n\\t\\u0000\\u001f"' in line.decode()
    assert line.count(b"\n") == 1


def test_dates_of_other_programs_become_utc() -> None:
    assert normal_date("2026-12-01T02:00:00.5+03:00") == "2026-11-30T23:00:00Z"


def test_slug() -> None:
    assert slugify("Банки Уругвай, 2-й чат!") == "banki_urugvai_2-i_chat"
    assert slugify("Ñandú  Щёлково") == "nandu_shchyolkovo"
    assert slugify("🙂") == "chat"
    assert len(slugify("a" * 90)) == 40


@pytest.mark.parametrize("key", ["2026-13_001", "2026-00_001", "2026-11_000", "2026-11_1", "../x"])
def test_wrong_part_keys(key: str) -> None:
    assert parse_part_key(key) is None


def test_part_keys() -> None:
    assert part_key("2026-11", 2) == "2026-11_002"
    assert parse_part_key("2026-11_999") == ("2026-11", 999)
    with pytest.raises(ValueError):
        part_key("2026-11", 1000)


def test_state_round_trip_drops_a_key_that_is_a_path() -> None:
    state = ChatState(chat_id=CHAT, title="Группа", updated_at="2026-12-01T04:00:13Z")
    state.chunks = {"2026-11_001": Chunk(1, 5, 5, 100), "../x": Chunk()}
    data = state.to_bytes()
    assert data.startswith(b'{\n  "v": 1,\n  "chat_id": -1001234567890,\n  "title": "')
    assert data.endswith(b'\n  "updated_at": "2026-12-01T04:00:13Z"\n}\n')
    again = ChatState.from_bytes(data)
    assert list(again.chunks) == ["2026-11_001"]
    assert again.chunks["2026-11_001"] == Chunk(1, 5, 5, 100)


def test_append_sorts_by_month_and_id(tmp_path: Path) -> None:
    archive = opened(tmp_path)
    archive.append([message(7, "2026-12-01T00:00:00Z"), message(6), message(5)])
    assert archive.folder.name == f"primer_gruppy_{CHAT}"
    assert ids(archive, "2026-11_001") == [5, 6]
    assert ids(archive, "2026-12_001") == [7]
    saved = load_state(archive.folder)
    assert saved is not None
    assert (saved.last_id, saved.newest_date) == (7, "2026-12-01T00:00:00Z")
    size = part_path(archive.folder, "2026-11_001").stat().st_size
    assert saved.chunks["2026-11_001"] == Chunk(2, 5, 6, size)


def test_full_part_is_followed_by_the_next(tmp_path: Path) -> None:
    archive = opened(tmp_path, limit=10)
    for msg_id in (1, 2, 3):
        archive.append([message(msg_id)])
    assert list_parts(archive.folder) == ["2026-11_001", "2026-11_002", "2026-11_003"]


def test_merge_keeps_the_lines_that_are_there(tmp_path: Path) -> None:
    archive = opened(tmp_path)
    archive.append([message(5), message(9)])
    path = part_path(archive.folder, "2026-11_001")
    strange = b'{"kind":"from the future",  "msg_id":5}\n'
    first, second = path.read_bytes().splitlines(keepends=True)
    path.write_bytes(first + strange + second)
    archive.merge([message(3), message(5, text="another"), message(7)])
    lines = path.read_bytes().splitlines(keepends=True)
    assert lines == [encode_line(message(3)), first, strange, encode_line(message(7)), second]
    assert archive.state.chunks["2026-11_001"].records == 4
    assert archive.state.chunks["2026-11_001"].first_id == 3


def test_message_comes_before_its_edit() -> None:
    now = "2026-11-30T16:00:00Z"
    edit = edit_record(CHAT, 5, now, "new", None, "event", now)
    lines = [Line(encode_line(record), record) for record in (edit, message(5), message(4))]
    ordered = [line.record["msg_id"] for line in in_order(lines) if line.record]
    kinds = [line.record["kind"] for line in in_order(lines) if line.record]
    assert (ordered, kinds) == ([4, 5, 5], ["message", "message", "edit"])


def test_line_that_reached_the_limit_stays_in_its_part() -> None:
    lines = [Line(b"x" * 6, None) for _ in range(5)]
    assert [len(group) for group in split_parts(lines, 10)] == [2, 2, 1]


def test_recovery_cuts_a_damaged_tail(tmp_path: Path) -> None:
    archive = opened(tmp_path)
    archive.append([message(1), message(2)])
    path = part_path(archive.folder, "2026-11_001")
    whole = path.read_bytes()
    path.write_bytes(whole + b'{"v":1,"kind":"mess')
    assert opened(tmp_path).state.last_id == 2
    assert path.read_bytes() == whole
    # A whole line without its end gets one.
    path.write_bytes(whole + encode_line(message(3)).rstrip(b"\n"))
    assert opened(tmp_path).state.last_id == 3
    assert path.read_bytes() == whole + encode_line(message(3))


def test_lost_state_is_rebuilt_and_older_history_is_left_alone(tmp_path: Path) -> None:
    archive = opened(tmp_path)
    archive.append([message(10), message(12)])
    (archive.folder / "state.json").write_bytes(b"{")
    state = opened(tmp_path).state
    assert (state.chat_id, state.last_id, state.floor_id) == (CHAT, 12, 10)


def test_part_deleted_by_hand_raises_the_floor(tmp_path: Path) -> None:
    archive = opened(tmp_path)
    archive.append([message(1, "2026-10-05T00:00:00Z"), message(8)])
    part_path(archive.folder, "2026-10_001").unlink()
    state = opened(tmp_path).state
    assert (state.floor_id, state.floor_reason) == (8, "manual_delete")


def test_interrupted_rewrite_is_finished(tmp_path: Path) -> None:
    commit_month(tmp_path, "2026-11", [b"old\n", b"old\n", b"old\n"])
    (tmp_path / ".2026-11_001.jsonl.new").write_bytes(b"new\n")
    (tmp_path / ".2026-11.commit.json").write_bytes(b'{"month": "2026-11", "parts": 1}')
    assert finish_commits(tmp_path) == {"2026-11"}
    assert list_parts(tmp_path) == ["2026-11_001"]
    assert part_path(tmp_path, "2026-11_001").read_bytes() == b"new\n"


def test_prepared_parts_without_a_journal_are_dropped(tmp_path: Path) -> None:
    commit_month(tmp_path, "2026-11", [b"old\n"])
    staged = tmp_path / ".2026-11_001.jsonl.new"
    staged.write_bytes(b"new\n")
    assert finish_commits(tmp_path) == set()
    assert not staged.exists()
    assert part_path(tmp_path, "2026-11_001").read_bytes() == b"old\n"


def test_known_messages_have_their_edits_and_deletions(tmp_path: Path) -> None:
    archive = opened(tmp_path)
    archive.append([message(1, "2026-11-01T00:00:00Z"), message(2), message(3)])
    now = "2026-12-01T00:00:00Z"
    archive.append(
        [
            edit_record(CHAT, 2, now, "corrected", None, "event", now),
            delete_record(CHAT, [1, 3], "event", now),
        ]
    )
    known = archive.known_since("2026-11-15T00:00:00Z")
    assert sorted(known) == [2, 3]
    assert (known[2].text, known[2].deleted, known[3].deleted) == ("corrected", False, True)


@pytest.mark.parametrize("line", [b"[]", b"{}", b"{", b'{"kind":"message","msg_id":"1"}'])
def test_unknown_lines(line: bytes) -> None:
    assert parse_record(line) is None


def test_second_writer_is_refused(tmp_path: Path) -> None:
    lock = ArchiveLock(tmp_path / "_homedeck.lock")
    with pytest.raises(ArchiveLocked):
        ArchiveLock(tmp_path / "_homedeck.lock")
    lock.release()
    ArchiveLock(tmp_path / "_homedeck.lock").release()
