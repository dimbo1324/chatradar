"""A message of Telethon as a record of the archive.

The types are recognised by the names of their classes, so this module works without Telethon.
"""

from collections.abc import Iterable
from typing import Any

from chatradar.collector.records import Record, edit_record, media_info, message_record
from chatradar.collector.refs import message_link
from chatradar.common.events import utc_now, utc_text

_SERVICES = {
    "ChatAddUser": "join",
    "ChatJoinedByLink": "join",
    "ChatJoinedByRequest": "join",
    "ChatDeleteUser": "leave",
    "PinMessage": "pin",
    "ChatEditTitle": "title_change",
    "ChatEditPhoto": "photo_change",
    "ChatDeletePhoto": "delete_photo",
    "ChatCreate": "created",
    "ChannelCreate": "created",
    "ChatMigrateTo": "migrate",
    "ChannelMigrateFrom": "migrate",
    "TopicCreate": "topic_create",
    "TopicEdit": "topic_edit",
    "PhoneCall": "call",
    "GroupCall": "call",
    "GroupCallScheduled": "call",
}
_TOP_REACTIONS = 5


def service_kind(message: Any) -> str | None:
    if not message.action:
        return None
    name = type(message.action).__name__.removeprefix("MessageAction")
    return _SERVICES.get(name, "other")


def reply_and_topic(header: Any) -> tuple[int | None, int | None]:
    """The answered message and the forum topic. A message that only lies in a topic has none."""
    reply = getattr(header, "reply_to_msg_id", None)
    if not getattr(header, "forum_topic", False):
        return reply, None
    topic = getattr(header, "reply_to_top_id", None) or reply
    return (None if reply == topic else reply), topic


def reaction_counts(reactions: Any) -> Record | None:
    results = getattr(reactions, "results", None)
    if not results:
        return None
    # A reaction of Telegram itself has an emoji; a custom one is only a picture.
    counts = [
        (getattr(item.reaction, "emoticon", None) or "custom", item.count) for item in results
    ]
    counts.sort(key=lambda item: -item[1])
    return {
        "total": sum(count for _, count in counts),
        "top": [[name, count] for name, count in counts[:_TOP_REACTIONS]],
    }


def hidden_urls(entities: Iterable[Any] | None) -> list[str]:
    """The links behind words; those in the text itself are visible there."""
    urls = [
        entity.url for entity in entities or () if type(entity).__name__ == "MessageEntityTextUrl"
    ]
    return list(dict.fromkeys(urls))


def _media_kind(message: Any) -> str:
    if type(message.media).__name__ == "MessageMediaPhoto":
        return "photo"
    for kind in ("sticker", "voice", "video_note", "audio", "video"):
        if getattr(message, kind, None):
            return kind
    return "document"


def map_media(message: Any) -> Record | None:
    # A web page has a picture too, but that is not a medium of the message.
    if type(message.media).__name__ not in ("MessageMediaPhoto", "MessageMediaDocument"):
        return None
    kind, file = _media_kind(message), message.file
    if file is None:
        # It destroyed itself or was removed.
        return media_info(kind)
    return media_info(
        kind,
        mime=file.mime_type,
        size=file.size,
        duration=None if file.duration is None else int(file.duration),
        width=file.width,
        height=file.height,
        file_name=file.name,
    )


def map_message(message: Any, chat_id: int, username: str | None) -> Record:
    reply_to, topic_id = reply_and_topic(message.reply_to)
    # Telethon names a channel as the sender of its posts; the archive leaves it out.
    named = message.from_id or message.is_private
    return message_record(
        chat_id=chat_id,
        msg_id=message.id,
        date=utc_text(message.date),
        edit_date=utc_text(message.edit_date) if message.edit_date else None,
        fetched_at=utc_now(),
        sender_id=message.sender_id if named else None,
        text=message.message or "",
        reply_to=reply_to,
        topic_id=topic_id,
        grouped_id=message.grouped_id,
        forwarded=bool(message.fwd_from),
        service=service_kind(message),
        link=message_link(chat_id, username, message.id),
        media=map_media(message),
        views=message.views,
        forwards=message.forwards,
        reactions=reaction_counts(message.reactions),
        urls=hidden_urls(message.entities),
    )


def map_edit(message: Any, chat_id: int, detected_by: str) -> Record:
    now = utc_now()
    return edit_record(
        chat_id,
        message.id,
        utc_text(message.edit_date) if message.edit_date else now,
        message.message or "",
        map_media(message),
        detected_by,
        now,
    )


def is_real_edit(message: Any) -> bool:
    """Reactions and views arrive as edits as well."""
    return bool(message.edit_date) and not getattr(message, "edit_hide", False)
