"""Search, questions, hot topics. Any text that is not a command is a question, so this router comes
last."""

from aiogram import F, Router
from aiogram.filters import Command, CommandObject
from aiogram.types import CallbackQuery, InlineKeyboardMarkup, Message
from aiogram.utils.chat_action import ChatActionSender

from chatradar.bot import views
from chatradar.bot.commands import query_and_period
from chatradar.bot.desk import Desk
from chatradar.bot.ui import AnswerButton, SearchButton, button, keyboard, redraw, reply

router = Router()

PAGE = 10
# The model may look into the archive many times before it answers.
ASK_SECONDS = 300


async def _search(desk: Desk, token: str, page: int) -> tuple[str, InlineKeyboardMarkup | None]:
    kept = desk.searches.get(token)
    if kept is None:
        return "Этот поиск уже забыт, повторите его.", None
    query, period = kept
    body = await desk.agent.call(
        "GET",
        "/v1/search",
        params={"q": query, "period": period, "limit": PAGE, "offset": page * PAGE},
        timeout=60,
    )
    row = []
    if page > 0:
        row.append(button("◀", SearchButton(token=token, page=page - 1)))
    if body.get("more"):
        row.append(button("▶", SearchButton(token=token, page=page + 1)))
    text = views.search_page(query, page, PAGE, body, desk.zone)
    return text, keyboard(row) if row else None


@router.message(Command("search"))
async def search(message: Message, command: CommandObject, desk: Desk) -> None:
    query, period = query_and_period(command.args or "")
    if not query:
        await reply(message, "Что искать? <code>/search счёт в банке | прошлый месяц</code>")
        return
    text, markup = await _search(desk, desk.searches.add(query, period), 0)
    await reply(message, text, markup)


@router.callback_query(SearchButton.filter())
async def turn_page(query: CallbackQuery, callback_data: SearchButton, desk: Desk) -> None:
    await redraw(query.message, *await _search(desk, callback_data.token, callback_data.page))


@router.message(Command("hot"))
async def show_hot(message: Message, command: CommandObject, desk: Desk) -> None:
    params = {"period": (command.args or "").strip() or "week", "limit": 10}
    items = await desk.control.call("GET", "/v1/hot", params=params, timeout=60)
    await reply(message, views.hot(items or []))


async def _answer(message: Message, desk: Desk, actor: str, question: str) -> None:
    async with ChatActionSender.typing(bot=message.bot, chat_id=message.chat.id):
        body = await desk.agent.call(
            "POST",
            "/v1/ask",
            json={"question": question, "period": "", "chats": []},
            actor=actor,
            timeout=ASK_SECONDS,
        )
    ratings = [
        button(icon, AnswerButton(id=body["answer_id"], rating=rating))
        for icon, rating in (("👍", 1), ("👎", -1))
    ]
    await reply(message, views.answer(body, desk.zone) or "Ответ пуст.", keyboard(ratings))


@router.message(Command("ask"))
async def ask(message: Message, command: CommandObject, desk: Desk, actor: str) -> None:
    question = (command.args or "").strip()
    if not question:
        await reply(message, "Напишите вопрос: <code>/ask что говорят о ценах на аренду?</code>")
        return
    await _answer(message, desk, actor, question)


@router.callback_query(AnswerButton.filter())
async def rate(query: CallbackQuery, callback_data: AnswerButton, desk: Desk, actor: str) -> str:
    path = f"/v1/answers/{callback_data.id}/rating"
    await desk.agent.call("POST", path, json={"rating": callback_data.rating}, actor=actor)
    return "Спасибо, запомнил"


@router.message(F.text.startswith("/"))
async def unknown(message: Message) -> None:
    await reply(message, "Не знаю такой команды: /help")


@router.message(F.text)
async def free_text(message: Message, desk: Desk, actor: str) -> None:
    await _answer(message, desk, actor, message.text or "")
