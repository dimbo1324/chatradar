"""Buttons and messages."""

from contextlib import suppress

from aiogram import Bot
from aiogram.exceptions import TelegramBadRequest
from aiogram.filters.callback_data import CallbackData
from aiogram.types import InlineKeyboardButton, InlineKeyboardMarkup, Message

from chatradar.bot.confirm import Action
from chatradar.bot.desk import Desk
from chatradar.bot.markup import split_html

CANCEL = "no"


class ChatButton(CallbackData, prefix="chat"):
    action: str
    id: int = 0


class SearchButton(CallbackData, prefix="find"):
    token: str
    page: int


class AnswerButton(CallbackData, prefix="ans"):
    id: int
    rating: int


class DigestButton(CallbackData, prefix="dig"):
    action: str
    id: int
    item: int = 0
    # How many items the digest had when the button was drawn: the numbers may have shifted since.
    count: int = 0


class JobButton(CallbackData, prefix="job"):
    action: str
    name: str


class InterestButton(CallbackData, prefix="int"):
    # A checksum of the name, which itself may be too long.
    key: int


class ConfirmButton(CallbackData, prefix="yes"):
    token: str


def button(text: str, data: CallbackData) -> InlineKeyboardButton:
    return InlineKeyboardButton(text=text, callback_data=data.pack())


def keyboard(*rows: list[InlineKeyboardButton]) -> InlineKeyboardMarkup:
    return InlineKeyboardMarkup(inline_keyboard=[row for row in rows if row])


async def send(
    bot: Bot, chat_id: int, text: str, markup: InlineKeyboardMarkup | None = None
) -> None:
    """In several messages when it is long; the buttons are under the last one."""
    parts = split_html(text) or ["—"]
    for part in parts[:-1]:
        await bot.send_message(chat_id, part)
    await bot.send_message(chat_id, parts[-1], reply_markup=markup)


async def reply(message: Message, text: str, markup: InlineKeyboardMarkup | None = None) -> None:
    assert message.bot is not None
    await send(message.bot, message.chat.id, text, markup)


async def redraw(message: Message, text: str, markup: InlineKeyboardMarkup | None = None) -> None:
    try:
        await message.edit_text(split_html(text)[0], reply_markup=markup)
    except TelegramBadRequest as error:
        if "not modified" not in error.message:
            raise


async def drop_buttons(message: Message) -> None:
    with suppress(TelegramBadRequest):
        await message.edit_reply_markup(reply_markup=None)


async def confirm(message: Message, desk: Desk, text: str, *choices: tuple[str, Action]) -> None:
    """Asks before a dangerous action. The buttons work for 60 seconds."""
    tokens = desk.confirmations.add(*(action for _, action in choices))
    rows = [
        [button(label, ConfirmButton(token=token))]
        for (label, _), token in zip(choices, tokens, strict=True)
    ]
    rows.append([button("Отмена", ConfirmButton(token=CANCEL))])
    await reply(message, f"{text}\n<i>Кнопка действует 60 секунд.</i>", keyboard(*rows))
