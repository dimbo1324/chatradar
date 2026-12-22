import json

import pytest

from chatradar.linker.extract import declared_language, is_readable
from chatradar.linker.guard import LinkError, is_public, parse_target, redirect_target
from chatradar.linker.sites import is_telegram, youtube_id
from chatradar.linker.youtube import subtitle_text, subtitle_url


@pytest.mark.parametrize("address", ["8.8.8.8", "93.184.215.14", "2606:4700:4700::1111"])
def test_public_addresses(address: str) -> None:
    assert is_public(address)


@pytest.mark.parametrize(
    "address",
    [
        "0.0.0.0",
        "10.0.0.1",
        "127.0.0.1",
        "100.64.0.1",
        "100.127.255.254",
        "169.254.169.254",
        "172.16.0.1",
        "192.168.1.1",
        "198.18.0.1",
        "224.0.0.1",
        "240.0.0.1",
        "255.255.255.255",
        "::",
        "::1",
        "::ffff:10.0.0.1",
        "::ffff:127.0.0.1",
        "::127.0.0.1",
        "64:ff9b::7f00:1",
        "2002:7f00:1::",
        "fc00::1",
        "fd12:3456::1",
        "fe80::1",
        "fe80::1%eth0",
        "fec0::1",
        "ff02::1",
        "not an address",
    ],
)
def test_addresses_that_are_never_opened(address: str) -> None:
    assert not is_public(address)


def test_target_is_normalised() -> None:
    target = parse_target("HTTPS://Пример.рф:443/путь?a=1#part")
    assert (target.scheme, target.host) == ("https", "xn--e1afmkfd.xn--p1ai")
    assert target.path == "/путь?a=1"
    assert parse_target("http://example.org").url == "http://example.org/"


@pytest.mark.parametrize(
    ("url", "code"),
    [
        ("ftp://example.org/", "bad_scheme"),
        ("file:///etc/passwd", "bad_scheme"),
        ("http://example.org:22/", "bad_port"),
        ("https://example.org:80/", "bad_port"),
        ("http://example.org:99999/", "bad_url"),
        ("http://user:invented@example.org/", "bad_url"),
        ("http:///path", "bad_url"),
        ("http://example.org\\@127.0.0.1/", "bad_url"),
        ("http://example.org/a\r\nHost: x", "bad_url"),
    ],
)
def test_targets_that_are_refused(url: str, code: str) -> None:
    with pytest.raises(LinkError) as caught:
        parse_target(url)
    assert caught.value.code == code


def test_redirects_are_joined() -> None:
    assert redirect_target("https://example.org/a/b", "../c") == "https://example.org/c"
    assert redirect_target("https://example.org/a", "//example.com/x") == "https://example.com/x"


def test_telegram_links() -> None:
    assert is_telegram("https://t.me/example/5")
    assert not is_telegram("https://example.org/t.me")


@pytest.mark.parametrize(
    "url",
    [
        "https://www.youtube.com/watch?v=abcdefghijk&t=5",
        "https://youtu.be/abcdefghijk?si=x",
        "https://m.youtube.com/shorts/abcdefghijk",
        "https://youtube.com/live/abcdefghijk",
    ],
)
def test_youtube_videos(url: str) -> None:
    assert youtube_id(url) == "abcdefghijk"


@pytest.mark.parametrize(
    "url",
    [
        "https://www.youtube.com/@example",
        "https://www.youtube.com/watch?v=../../x",
        "https://example.org/watch?v=abcdefghijk",
    ],
)
def test_not_youtube_videos(url: str) -> None:
    assert youtube_id(url) is None


def track(url: str) -> list[dict[str, str]]:
    return [{"ext": "vtt", "url": "other"}, {"ext": "json3", "url": url}]


def test_subtitles_written_by_people_come_first() -> None:
    info = {
        "language": "es",
        "subtitles": {"live_chat": track("chat"), "de": track("written")},
        "automatic_captions": {"es-orig": track("automatic"), "ru": track("translated")},
    }
    assert subtitle_url(info) == ("de", "written")
    info["subtitles"] = {}
    assert subtitle_url(info) == ("es", "automatic")
    assert subtitle_url({}) is None


def test_subtitle_text() -> None:
    events = [{"segs": [{"utf8": "one"}, {"utf8": " two"}]}, {"segs": [{"utf8": "\n"}]}, {}]
    assert subtitle_text(json.dumps({"events": events}).encode()) == "one two"
    assert subtitle_text(b"<html>") == ""


def test_language_of_a_page() -> None:
    assert declared_language(b'<!doctype html><html class="a" lang="es-UY">') == "es"
    assert declared_language(b"<html><body>") == ""


def test_types_worth_reading() -> None:
    assert is_readable("text/html") and is_readable("application/pdf")
    assert not is_readable("image/png")
