"""Help, leaving a dialogue and the buttons of confirmation."""

from aiogram import Router
from aiogram.filters import Command, CommandStart
from aiogram.types import CallbackQuery, Message

from chatradar.bot.desk import Desk
from chatradar.bot.ui import CANCEL, ConfirmButton, redraw, reply
from chatradar.bot.views import HELP, error_text
from chatradar.common.http import ApiError

router = Router()


@router.message(CommandStart())
@router.message(Command("help"))
async def show_help(message: Message) -> None:
    await reply(message, HELP)


@router.message(Command("cancel"))
async def cancel(message: Message) -> None:
    # The dialogue has been ended already, as by any command.
    await reply(message, "Хорошо, отменил.")


@router.callback_query(ConfirmButton.filter())
async def confirmed(query: CallbackQuery, callback_data: ConfirmButton, desk: Desk) -> None:
    if callback_data.token == CANCEL:
        await redraw(query.message, "Отменено.")
        return
    action = desk.confirmations.take(callback_data.token)
    if action is None:
        await redraw(query.message, "Время вышло, ничего не сделано. Повторите команду.")
        return
    try:
        text = await action()
    except ApiError as error:
        text = error_text(error)
    await redraw(query.message, text)
