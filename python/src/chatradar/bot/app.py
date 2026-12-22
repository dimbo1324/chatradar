"""Long polling and the events of the other services."""

import asyncio
import logging
from contextlib import suppress
from zoneinfo import ZoneInfo

from aiogram import Bot, Dispatcher
from aiogram.client.default import DefaultBotProperties
from aiogram.enums import ParseMode
from aiogram.exceptions import TelegramAPIError, TelegramNetworkError, TelegramServerError
from aiogram.types import BotCommand, BotCommandScopeChat

from chatradar.bot import basics, chats, digests, login, questions, server
from chatradar.bot.access import Guard, OwnerOnly
from chatradar.bot.desk import Desk
from chatradar.bot.journal import PostJournal
from chatradar.bot.publish import Messenger
from chatradar.bot.settings import BotSettings
from chatradar.common.http import ApiClient
from chatradar.common.service import Runtime

log = logging.getLogger(__name__)

COMMANDS = {
    "search": "поиск",
    "ask": "вопрос по чатам",
    "hot": "горячие темы",
    "digest": "собрать дайджест",
    "digests": "черновики и история",
    "chats": "список чатов",
    "add": "добавить чат",
    "pause": "остановить сбор",
    "resume": "продолжить сбор",
    "status": "состояние сервера",
    "jobs": "расписание",
    "media": "распознавание файлов",
    "interests": "ваши темы",
    "settings": "настройки дайджеста",
    "login": "вход в Telegram",
    "help": "справка",
}


def _dispatcher(settings: BotSettings, control: ApiClient, desk: Desk) -> Dispatcher:
    dispatcher = Dispatcher(desk=desk)
    dispatcher.update.outer_middleware(OwnerOnly(settings.owner_ids, control))
    dispatcher.message.middleware(Guard())
    dispatcher.callback_query.middleware(Guard())
    # The questions come last: they take any text.
    dispatcher.include_routers(
        basics.router, chats.router, digests.router, server.router, login.router, questions.router
    )
    return dispatcher


async def _reach_telegram(bot: Bot, runtime: Runtime) -> bool:
    """False when the service was stopped before."""
    while True:
        try:
            await bot.me()
            return True
        except (TelegramNetworkError, TelegramServerError) as error:
            log.warning("no connection to telegram", extra={"code": type(error).__name__})
        if not await runtime.sleep(10):
            return False


async def _set_menu(bot: Bot, owners: frozenset[int]) -> None:
    """Only the owners see the list of commands."""
    menu = [BotCommand(command=name, description=text) for name, text in COMMANDS.items()]
    for owner in owners:
        # Fails until the owner has started the bot.
        with suppress(TelegramAPIError):
            await bot.set_my_commands(menu, scope=BotCommandScopeChat(chat_id=owner))


async def _stop_polling(dispatcher: Dispatcher, runtime: Runtime) -> None:
    await runtime.stop.wait()
    with suppress(RuntimeError):
        await dispatcher.stop_polling()


async def main(runtime: Runtime, settings: BotSettings) -> None:
    zone = ZoneInfo(settings.timezone)
    token = settings.internal_token.get_secret_value()
    bot = Bot(
        settings.bot_token.get_secret_value(),
        default=DefaultBotProperties(parse_mode=ParseMode.HTML, link_preview_is_disabled=True),
    )
    async with (
        bot,
        ApiClient(settings.control_api_url, token) as control,
        ApiClient(settings.agent_url, token) as agent,
    ):
        if not await _reach_telegram(bot, runtime):
            return
        await _set_menu(bot, settings.owner_ids)
        dispatcher = _dispatcher(settings, control, Desk(control, agent, zone))
        journal = PostJournal(settings.bot_state_dir)
        messenger = Messenger(bot, control, settings.owner_ids, zone, journal)
        bus = runtime.bus
        async with asyncio.TaskGroup() as group:
            group.create_task(
                dispatcher.start_polling(
                    bot,
                    handle_signals=False,
                    close_bot_session=False,
                    allowed_updates=["message", "callback_query"],
                )
            )
            group.create_task(_stop_polling(dispatcher, runtime))
            group.create_task(bus.consume("ALERT", ["evt.alert"], messenger.on_alert))
            subjects = ["digest.draft", "digest.publish"]
            group.create_task(bus.consume("DIGEST", subjects, messenger.on_digest))
