"""Signing the collector in. The password of the account is never asked for here: what is sent to a
bot stays in the history of Telegram."""

from contextlib import suppress

from aiogram import F, Router
from aiogram.exceptions import TelegramAPIError
from aiogram.filters import Command
from aiogram.fsm.context import FSMContext
from aiogram.fsm.state import State, StatesGroup
from aiogram.types import Message

from chatradar.bot.commands import login_code, phone_number
from chatradar.bot.desk import Desk
from chatradar.bot.ui import reply
from chatradar.bot.views import login_step

router = Router()

# The collector talks to Telegram meanwhile; control-api gives it 90 seconds.
SECONDS = 100


class Login(StatesGroup):
    phone = State()
    code = State()


@router.message(Command("login"))
async def start(message: Message, state: FSMContext) -> None:
    await state.set_state(Login.phone)
    await reply(
        message,
        "Вход коллектора в ваш аккаунт Telegram. Пришлите номер телефона аккаунта с кодом страны. "
        "Передумали — /cancel",
    )


async def _step(
    message: Message, desk: Desk, actor: str, state: FSMContext, name: str, value: str
) -> None:
    # Neither the number nor the code has to stay in the chat.
    with suppress(TelegramAPIError):
        await message.delete()
    path = "/v1/telegram/login/" + ("start" if name == "phone" else "code")
    body = await desk.control.call("POST", path, json={name: value}, actor=actor, timeout=SECONDS)
    if body.get("step") == "code_sent":
        await state.set_state(Login.code)
    else:
        await state.clear()
    await reply(message, login_step(body))


@router.message(Login.phone, F.text, ~F.text.startswith("/"))
async def take_phone(message: Message, desk: Desk, actor: str, state: FSMContext) -> None:
    phone = phone_number(message.text or "")
    if not phone:
        await reply(message, "Это не похоже на номер. Пример: <code>+598 99 000 000</code>")
        return
    await _step(message, desk, actor, state, "phone", phone)


@router.message(Login.code, F.text, ~F.text.startswith("/"))
async def take_code(message: Message, desk: Desk, actor: str, state: FSMContext) -> None:
    code = login_code(message.text or "")
    if not code:
        await reply(message, "Это не похоже на код. Пример: <code>1 2 3 4 5</code>")
        return
    await _step(message, desk, actor, state, "code", code)
