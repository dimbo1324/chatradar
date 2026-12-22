"""Telegram through Telethon. It only reads: nothing is sent, joined or marked read."""

import asyncio
import logging
from collections.abc import Awaitable, Callable
from pathlib import Path
from typing import Any, NamedTuple

from telethon import TelegramClient, events, functions, utils
from telethon.errors import (
    AuthKeyDuplicatedError,
    ChannelInvalidError,
    ChannelPrivateError,
    ChatForbiddenError,
    ChatIdInvalidError,
    FloodWaitError,
    InviteHashExpiredError,
    InviteHashInvalidError,
    PasswordHashInvalidError,
    PeerIdInvalidError,
    PhoneCodeEmptyError,
    PhoneCodeExpiredError,
    PhoneCodeInvalidError,
    PhoneNumberBannedError,
    PhoneNumberInvalidError,
    RPCError,
    SessionPasswordNeededError,
    UnauthorizedError,
    UsernameInvalidError,
    UsernameNotOccupiedError,
)

from chatradar.collector.refs import parse_ref
from chatradar.collector.settings import CollectorSettings

log = logging.getLogger(__name__)

PAGE = 100
LONG_FLOOD_SECONDS = 600
_DIALOG_LIMIT = 1000
_NO_ACCESS = (ChannelPrivateError, ChannelInvalidError, ChatForbiddenError, ChatIdInvalidError)


class SignedOut(Exception):
    """The session is not valid (any more)."""


class AccessError(Exception):
    """The chat cannot be read. The code is a short fixed word."""

    def __init__(self, code: str) -> None:
        super().__init__(code)
        self.code = code


class ChatInfo(NamedTuple):
    peer: Any
    chat_id: int
    title: str
    username: str | None
    kind: str


def _kind(entity: Any) -> str:
    name = type(entity).__name__
    if name.endswith("Forbidden"):
        raise AccessError("no_access")
    if name == "User":
        return "user"
    if name == "Chat":
        return "group"
    grouped = getattr(entity, "megagroup", False) or getattr(entity, "gigagroup", False)
    return "supergroup" if grouped else "channel"


def _username(entity: Any) -> str | None:
    if name := getattr(entity, "username", None):
        return name
    for item in getattr(entity, "usernames", None) or ():
        if item.active:
            return item.username
    return None


def describe(entity: Any) -> ChatInfo:
    return ChatInfo(
        peer=utils.get_input_peer(entity),
        chat_id=utils.get_peer_id(entity),
        title=utils.get_display_name(entity),
        username=_username(entity),
        kind=_kind(entity),
    )


class LoginResult(NamedTuple):
    step: str
    problem: str = ""
    wait_seconds: int = 0


class Gateway:
    def __init__(
        self,
        settings: CollectorSettings,
        on_update: Callable[[str, Any], None],
        on_flood: Callable[[int], Awaitable[None]],
    ) -> None:
        self._settings = settings
        self._on_update = on_update
        self._on_flood = on_flood
        self._client: TelegramClient | None = None
        self._phone = ""
        self._turn = asyncio.Lock()
        self._next_at = 0.0
        self._dialogs_at = 0.0
        self.signed_in = asyncio.Event()

    @property
    def client(self) -> TelegramClient:
        if self._client is None:
            raise ConnectionError("telegram is not connected")
        return self._client

    @property
    def connected(self) -> bool:
        return self._client is not None and self._client.is_connected()

    async def connect(self) -> None:
        """Connects and looks whether the saved session is signed in. Never asks for anything."""
        settings = self._settings
        settings.tg_session.parent.mkdir(parents=True, exist_ok=True)
        await self.close()
        client = TelegramClient(
            str(settings.tg_session),
            settings.tg_api_id,
            settings.tg_api_hash.get_secret_value(),
            device_model="chatradar",
            system_version="1.0",
            app_version="1.0",
            connection_retries=5,
            retry_delay=5,
            # Every wait is taken here, where it can be shown and stops all requests.
            flood_sleep_threshold=0,
        )
        for kind, builder in (
            ("new", events.NewMessage()),
            ("edit", events.MessageEdited()),
            ("delete", events.MessageDeleted()),
        ):
            client.add_event_handler(self._handler(kind), builder)
        await client.connect()
        self._client = client
        try:
            if await client.is_user_authorized():
                await self._welcome()
        except BaseException:
            await self.close()
            raise

    def _handler(self, kind: str) -> Callable[[Any], Awaitable[None]]:
        async def handle(event: Any) -> None:
            self._on_update(kind, event)

        return handle

    async def _welcome(self) -> None:
        # The updates begin to flow only after the account has asked for something.
        await self.client.get_me()
        self.signed_in.set()
        log.info("signed in to telegram")

    async def close(self) -> None:
        client, self._client = self._client, None
        self.signed_in.clear()
        if client:
            await client.disconnect()

    # Requests

    async def _call[T](self, make: Callable[[], Awaitable[T]]) -> T:
        """One request at a time with a pause between them; waits as long as Telegram demands."""
        loop = asyncio.get_running_loop()
        while True:
            async with self._turn:
                await asyncio.sleep(max(0.0, self._next_at - loop.time()))
                pause = self._settings.tg_pause
                try:
                    return await make()
                except FloodWaitError as error:
                    pause = error.seconds + 1
                    log.warning("flood wait", extra={"seconds": pause})
                    if pause >= LONG_FLOOD_SECONDS:
                        await self._on_flood(pause)
                except (UnauthorizedError, AuthKeyDuplicatedError) as error:
                    self.signed_in.clear()
                    log.error("the session is not valid", extra={"code": type(error).__name__})
                    raise SignedOut from None
                except _NO_ACCESS:
                    raise AccessError("no_access") from None
                finally:
                    self._next_at = loop.time() + pause

    async def resolve(self, ref: str, chat_id: int | None) -> ChatInfo:
        """Finds the chat. By id when it is known: resolving names is what Telegram limits most."""
        if chat_id is not None and (entity := await self._by_id(chat_id)):
            return describe(entity)
        try:
            kind, value = parse_ref(ref)
        except ValueError:
            raise AccessError("bad_ref") from None
        if kind == "invite":
            return describe(await self._by_invite(value))
        if kind == "id":
            entity = await self._by_id(int(value))
        else:
            entity = await self._by_username(value)
        if not entity:
            raise AccessError("not_found")
        return describe(entity)

    async def _by_username(self, name: str) -> Any:
        try:
            return await self._call(lambda: self.client.get_entity(name))
        except (ValueError, UsernameInvalidError, UsernameNotOccupiedError):
            return None

    async def _by_id(self, chat_id: int) -> Any:
        """Works for the chats the session has met; the list of dialogs makes it meet the rest."""
        for _ in range(2):
            try:
                return await self._call(lambda: self.client.get_entity(chat_id))
            except (ValueError, PeerIdInvalidError):
                now = asyncio.get_running_loop().time()
                if self._dialogs_at and now - self._dialogs_at < 3600:
                    return None
                await self._load_dialogs()
        return None

    async def _by_invite(self, invite: str) -> Any:
        """The chat of an invitation the account has already accepted. It is never accepted here."""
        request = functions.messages.CheckChatInviteRequest(hash=invite)
        try:
            answer = await self._call(lambda: self.client(request))
        except (InviteHashExpiredError, InviteHashInvalidError):
            raise AccessError("invite_expired") from None
        if type(answer).__name__ != "ChatInviteAlready":
            raise AccessError("not_member")
        return answer.chat

    async def _load_dialogs(self) -> Any:
        self._dialogs_at = asyncio.get_running_loop().time()
        return await self._call(
            lambda: self.client.get_dialogs(limit=_DIALOG_LIMIT, ignore_migrated=True)
        )

    async def dialogs(self) -> list[ChatInfo]:
        """The groups and channels of the account; private conversations are left out."""
        found = []
        for dialog in await self._load_dialogs():
            if not dialog.is_user:
                try:
                    found.append(describe(dialog.entity))
                except AccessError:
                    continue
        return found

    async def newest_id(self, chat: ChatInfo) -> int:
        messages = await self._call(lambda: self.client.get_messages(chat.peer, limit=1))
        return messages[0].id if messages else 0

    async def newer(self, chat: ChatInfo, after_id: int) -> list[Any]:
        """The next page after the message, from old to new."""
        return await self._call(
            lambda: self.client.get_messages(chat.peer, limit=PAGE, min_id=after_id, reverse=True)
        )

    async def older(self, chat: ChatInfo, before_id: int, floor_id: int) -> list[Any]:
        """The page before the message (0: the newest one), from new to old, down to the floor."""
        return await self._call(
            lambda: self.client.get_messages(
                chat.peer, limit=PAGE, offset_id=before_id, min_id=floor_id
            )
        )

    async def message(self, chat: ChatInfo, msg_id: int) -> Any:
        return await self._call(lambda: self.client.get_messages(chat.peer, ids=msg_id))

    async def download(self, message: Any, path: Path) -> bool:
        """False when there is nothing to download any more."""

        async def fetch() -> Any:
            with path.open("wb") as file:
                return await self.client.download_media(message, file=file)

        return await self._call(fetch) is not None and path.stat().st_size > 0

    # Signing in. The errors are answers for the owner, so nothing is raised for them.

    async def login_start(self, phone: str) -> LoginResult:
        if self.signed_in.is_set():
            return LoginResult("signed_in")
        self._phone = phone
        try:
            await self.client.send_code_request(phone)
        except PhoneNumberInvalidError:
            return LoginResult("failed", "phone_invalid")
        except PhoneNumberBannedError:
            return LoginResult("failed", "phone_banned")
        except FloodWaitError as error:
            return LoginResult("failed", "flood_wait", error.seconds)
        except RPCError:
            return LoginResult("failed", "telegram_error")
        return LoginResult("code_sent")

    async def login_code(self, code: str) -> LoginResult:
        if self.signed_in.is_set():
            return LoginResult("signed_in")
        if not self._phone:
            return LoginResult("failed", "not_started")
        try:
            await self.client.sign_in(phone=self._phone, code=code)
        except SessionPasswordNeededError:
            return LoginResult("password_needed")
        except (PhoneCodeInvalidError, PhoneCodeEmptyError):
            return LoginResult("code_sent", "code_invalid")
        except PhoneCodeExpiredError:
            return LoginResult("failed", "code_expired")
        except FloodWaitError as error:
            return LoginResult("failed", "flood_wait", error.seconds)
        except RPCError:
            return LoginResult("failed", "telegram_error")
        return await self._finish_login()

    async def login_password(self, password: str) -> LoginResult:
        if self.signed_in.is_set():
            return LoginResult("signed_in")
        try:
            await self.client.sign_in(password=password)
        except PasswordHashInvalidError:
            return LoginResult("password_needed", "password_invalid")
        except FloodWaitError as error:
            return LoginResult("failed", "flood_wait", error.seconds)
        except RPCError:
            return LoginResult("failed", "telegram_error")
        return await self._finish_login()

    async def _finish_login(self) -> LoginResult:
        self._phone = ""
        if not await self.client.is_user_authorized():
            return LoginResult("failed", "not_authorized")
        await self._welcome()
        return LoginResult("signed_in")

    async def logout(self) -> bool:
        """Ends the session at Telegram and removes its file."""
        client = self.client
        if not await client.log_out():
            return False
        self._client = None
        self.signed_in.clear()
        return True
