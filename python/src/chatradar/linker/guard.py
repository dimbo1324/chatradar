"""Which addresses may be opened. The check is made for every request and every redirect, and the
connection goes to the very address that was checked: a name cannot change its mind in between."""

import asyncio
import socket
from ipaddress import IPv4Address, IPv6Address, IPv6Network, ip_address
from typing import NamedTuple
from urllib.parse import SplitResult, urljoin, urlsplit

PORTS = {"http": 80, "https": 443}

# IPv6 addresses that carry an IPv4 one inside: a way around the check.
_TRANSLATED = (
    IPv6Network("64:ff9b::/96"),
    IPv6Network("64:ff9b:1::/48"),
    IPv6Network("2002::/16"),
    IPv6Network("2001::/32"),
    IPv6Network("::/96"),
)


class LinkError(Exception):
    """The link gives no text. The code is a short fixed word."""

    def __init__(self, code: str, *, again: bool = False, skipped: bool = False) -> None:
        super().__init__(code)
        self.code = code
        # Worth another attempt later.
        self.again = again
        # Nothing went wrong, such links are just not read.
        self.skipped = skipped


class Target(NamedTuple):
    url: str
    scheme: str
    host: str
    # The path with the query, as it is sent.
    path: str


def is_public(address: str) -> bool:
    try:
        ip: IPv4Address | IPv6Address = ip_address(address.split("%")[0])
    except ValueError:
        return False
    if isinstance(ip, IPv6Address):
        if ip.ipv4_mapped:
            ip = ip.ipv4_mapped
        elif ip.is_site_local or any(ip in network for network in _TRANSLATED):
            return False
    # is_global leaves out the private, loopback, link-local and carrier (100.64/10) networks.
    return ip.is_global and not (ip.is_multicast or ip.is_reserved or ip.is_unspecified)


def _split(url: str) -> SplitResult:
    try:
        parts = urlsplit(url)
        _ = parts.port
    except ValueError:
        raise LinkError("bad_url") from None
    return parts


def parse_target(url: str) -> Target:
    """Only http and https on their own ports, without a login inside the address."""
    if any(ord(character) <= 32 or character == "\\" for character in url):
        raise LinkError("bad_url")
    parts = _split(url)
    scheme = parts.scheme.lower()
    if scheme not in PORTS:
        raise LinkError("bad_scheme")
    if parts.username is not None or parts.password is not None:
        raise LinkError("bad_url")
    if parts.port not in (None, PORTS[scheme]):
        raise LinkError("bad_port")
    try:
        host = (parts.hostname or "").rstrip(".").encode("idna").decode().lower()
    except UnicodeError:
        raise LinkError("bad_url") from None
    if not host:
        raise LinkError("bad_url")
    path = parts.path or "/"
    if parts.query:
        path += "?" + parts.query
    shown = f"[{host}]" if ":" in host else host
    return Target(f"{scheme}://{shown}{path}", scheme, host, path)


def redirect_target(current: str, location: str) -> str:
    try:
        return urljoin(current, location.strip())
    except ValueError:
        raise LinkError("bad_url") from None


async def resolve(host: str, port: int) -> str:
    """The address to connect to. One private address among the answers is enough to refuse."""
    loop = asyncio.get_running_loop()
    try:
        async with asyncio.timeout(10):
            found = await loop.getaddrinfo(host, port, type=socket.SOCK_STREAM)
    except (OSError, UnicodeError, TimeoutError):
        raise LinkError("dns", again=True) from None
    addresses = [str(item[4][0]) for item in found]
    if not addresses:
        raise LinkError("dns", again=True)
    if not all(is_public(address) for address in addresses):
        raise LinkError("blocked_address")
    # Containers often have no route for IPv6.
    return next((address for address in addresses if ":" not in address), addresses[0])
