"""Answers of control-api and agent as messages for the owner. HTML of the Bot API, in Russian."""

from datetime import datetime, tzinfo
from typing import Any

from chatradar.bot.markup import answer_html, cut, esc, link
from chatradar.common.http import ApiError

Json = dict[str, Any]

PHASES = {
    "recover": "проверка архива",
    "head_backfill": "загрузка истории",
    "catch_up": "догоняет",
    "live": "на связи",
    "paused": "пауза",
    "no_access": "нет доступа",
}
PROBLEMS = {
    "bad_ref": "ссылка не распознана",
    "not_found": "чат не найден",
    "not_member": "аккаунт не состоит в чате",
    "invite_expired": "приглашение не действует",
    "no_access": "нет доступа",
    "duplicate": "этот чат уже есть в списке под другой ссылкой",
    "archive_error": "ошибка файлов архива",
    "telegram_error": "ошибка Telegram",
}
LOGIN_PROBLEMS = {
    "phone_invalid": "неверный номер",
    "phone_banned": "номер заблокирован в Telegram",
    "flood_wait": "Telegram просит подождать",
    "telegram_error": "ошибка Telegram",
    "not_started": "вход не начат",
    "code_invalid": "неверный код",
    "code_expired": "код устарел или был отправлен без разделителей",
    "not_authorized": "Telegram не подтвердил вход",
}
DIGEST_STATUSES = {
    "draft": "📝 черновик",
    "approved": "⏳ одобрен",
    "published": "✅ опубликован",
    "rejected": "⛔ отклонён",
}
MEDIA_TYPES = {
    "voice": "голосовые",
    "video_note": "кружки",
    "audio": "аудио",
    "photo": "фото",
    "document": "документы",
    "video": "видео",
    "link": "ссылки",
}
MEDIA_STATUSES = {
    "absent": "не скачано",
    "pending": "в очереди",
    "done": "готово",
    "failed": "ошибка",
    "skipped": "пропущено",
}
LEVELS = {"info": "ℹ️", "warning": "⚠️", "critical": "🚨"}

HELP = """<b>Поиск и ответы</b>
Просто напишите вопрос — отвечу по сообщениям чатов, со ссылками.
/ask вопрос — то же самое
/search слова | период — поиск; период можно не писать: <code>счёт в банке | прошлый месяц</code>
/hot период — горячие темы, по умолчанию за неделю

<b>Дайджесты</b>
/digest период @канал — собрать черновик; и то и другое можно не писать
/digests — черновики и история

<b>Чаты</b>
/chats — список и управление
/add ссылка или @имя — добавить чат
/pause, /resume — остановить и продолжить сбор; с названием чата — только его

<b>Сервер</b>
/status — состояние
/jobs — расписание
/media — распознавание файлов
/interests — ваши темы
/settings — настройки дайджеста
/login — вход в Telegram
/cancel — выйти из диалога"""


def local_time(value: str | None, zone: tzinfo) -> str:
    """`20.12 15:04`, only the date when it is another year."""
    if not value:
        return "—"
    try:
        moment = datetime.fromisoformat(value).astimezone(zone)
    except (ValueError, OverflowError):
        return "—"
    this_year = moment.year == datetime.now(zone).year
    return moment.strftime("%d.%m %H:%M" if this_year else "%d.%m.%Y")


def number(value: int | None) -> str:
    """`1 234 567` with narrow spaces."""
    return f"{value or 0:,}".replace(",", "\u202f")


def error_text(error: ApiError) -> str:
    if error.message:
        return esc(error.message[:1].upper() + error.message[1:])
    if error.code == "unavailable":
        return "Сервис не отвечает. Попробуйте позже или посмотрите /status."
    return f"Ошибка: {esc(error.code)}"


def status(body: Json, zone: tzinfo) -> str:
    lines = [f"<b>chatradar</b> {esc(body.get('version') or '')}".rstrip(), ""]
    for service in body.get("services") or []:
        alive = service.get("alive", service.get("ok", True))
        name = service.get("service") or service.get("name") or "?"
        seen = service.get("at") or service.get("last_seen")
        line = f"{'🟢' if alive else '🔴'} {esc(name)}"
        lines.append(line if alive else f"{line} — был на связи {local_time(seen, zone)}")
    collector = body.get("collector") or {}
    if collector:
        signed_in = collector.get("account") == "signed_in"
        lines += ["", "<b>Telegram:</b> " + ("вход выполнен" if signed_in else "нет входа, /login")]
        if collector.get("paused"):
            lines.append("⏸ сбор на паузе, /resume")
        chats = collector.get("chats") or []
        live = sum(chat.get("phase") == "live" for chat in chats)
        if chats:
            lines.append(f"чатов на связи: {live} из {len(chats)}")
        troubled = sum(bool(chat.get("problem")) for chat in chats)
        if troubled:
            lines.append(f"⚠️ с проблемами: {troubled}, см. /chats")
    waiting = []
    for queue in body.get("queues") or []:
        pending = queue.get("pending") or 0
        if pending:
            name = queue.get("consumer") or queue.get("name") or queue.get("stream") or "?"
            stream = queue.get("stream")
            label = f"{name} ({stream})" if stream and stream != name else name
            waiting.append(f"{esc(label)}: {number(pending)}")
    lines += ["", "<b>Очереди:</b> " + (", ".join(waiting) or "пусто")]
    lines.append(f"<b>Сообщений:</b> {number(body.get('messages'))}")
    disk = body.get("disk")
    if isinstance(disk, dict) and disk.get("free") and disk.get("total"):
        gigabytes = 1024**3
        free, total = disk["free"] / gigabytes, disk["total"] / gigabytes
        lines.append(f"<b>Диск:</b> свободно {free:.0f} из {total:.0f} ГБ")
    return "\n".join(lines)


def chat_name(chat: Json) -> str:
    return chat.get("title") or chat.get("ref") or "чат"


def _chat_state(chat: Json) -> str:
    if not chat.get("enabled", True):
        return "⏸"
    if chat.get("problem"):
        return "⚠️"
    return "🟢" if chat.get("phase") == "live" else "🔄"


def chat_list(chats: list[Json]) -> str:
    if not chats:
        return "Чатов пока нет. Добавьте первый: /add @имя или /add ссылка."
    lines = [f"<b>Чаты: {len(chats)}</b>", ""]
    for chat in chats:
        state = f"{_chat_state(chat)} {esc(cut(chat_name(chat), 60))}"
        lines.append(f"{state} — {number(chat.get('messages'))}")
    return "\n".join([*lines, "", "Нажмите на чат, чтобы управлять им."])


def chat_card(chat: Json, zone: tzinfo) -> str:
    phase = str(chat.get("phase") or "")
    state = PHASES.get(phase, esc(phase) or "ждёт коллектора")
    if not chat.get("enabled", True):
        state = "пауза"
    lines = [f"<b>{esc(chat_name(chat))}</b>"]
    if chat.get("username"):
        lines.append("@" + esc(chat["username"]))
    lines += [
        f"Состояние: {state}",
        f"Сообщений: {number(chat.get('messages'))}",
        f"Добавлен: {local_time(chat.get('added_at'), zone)}",
    ]
    if problem := chat.get("problem"):
        lines.append(f"⚠️ {PROBLEMS.get(problem, esc(problem))}")
    if chat.get("local_only"):
        lines.append("🔒 только локальная модель")
    if chat.get("lang_hint"):
        lines.append(f"Язык: {esc(chat['lang_hint'])}")
    if chat.get("tags"):
        lines.append("Метки: " + esc(", ".join(chat["tags"])))
    return "\n".join(lines)


def _source(hit: Json, zone: tzinfo) -> str:
    title = cut(hit.get("chat_title") or "чат", 50)
    return f"{link(hit.get('link') or '', title)}, {local_time(hit.get('date'), zone)}"


def search_page(query: str, page: int, size: int, body: Json, zone: tzinfo) -> str:
    hits = body.get("hits") or []
    if not hits:
        return "Ничего не нашлось." if page == 0 else "Больше ничего нет."
    lines = [f"🔎 <b>{esc(cut(query, 100))}</b>, страница {page + 1}"]
    if body.get("degraded"):
        lines.append("<i>Поиск по смыслу сейчас недоступен, только по словам.</i>")
    for place, hit in enumerate(hits, page * size + 1):
        copies = f" · копий: {hit['copies']}" if hit.get("copies") else ""
        lines += [
            "",
            f"{place}. {_source(hit, zone)}{copies}",
            esc(cut(hit.get("snippet") or "", 200)),
        ]
    return "\n".join(lines)


def answer(body: Json, zone: tzinfo) -> str:
    citations = body.get("citations") or []
    text = answer_html(body.get("answer") or "", [hit.get("link") or "" for hit in citations])
    if not citations:
        return text
    sources = [f"[{place}] {_source(hit, zone)}" for place, hit in enumerate(citations, 1)]
    return "\n".join([text, "", "<b>Источники</b>", *sources])


def hot(items: list[Json]) -> str:
    if not items:
        return "За этот период ничего заметного."
    icons = {"msgs": "💬", "authors": "👥", "views": "👁", "forwards": "↗️", "reactions": "❤️"}
    lines = ["🔥 <b>Горячие темы</b>"]
    for item in items:
        features = item.get("features") or {}
        facts = [
            f"{icon} {number(features[name])}"
            for name, icon in icons.items()
            if features.get(name)
        ]
        title = cut(item.get("title") or "без названия", 200)
        chat = esc(cut(item.get("chat_title") or "", 50))
        lines += [
            "",
            f"{item.get('rank')}. {link(item.get('link') or '', title)}",
            " · ".join(part for part in (chat, *facts) if part),
        ]
    return "\n".join(lines)


def digest_post(digest: Json) -> str:
    """The post for the channel."""
    lines = [f"<b>{esc(digest.get('title') or 'Дайджест')}</b>"]
    for place, item in enumerate(digest.get("items") or [], 1):
        lines += ["", f"<b>{place}. {esc(item.get('title') or '')}</b>"]
        if item.get("text"):
            lines.append(esc(item["text"]))
        links = [
            link(one.get("url") or "", cut(one.get("title") or "источник", 60))
            for one in item.get("links") or []
            if one.get("url")
        ]
        if links:
            lines.append(" · ".join(links))
    return "\n".join(lines)


def digest_draft(digest: Json, zone: tzinfo) -> str:
    """The post with a heading for the owner."""
    period = f"{local_time(digest.get('period_from'), zone)} – "
    period += local_time(digest.get("period_to"), zone)
    state = DIGEST_STATUSES.get(digest.get("status") or "", "")
    target = esc(digest.get("target") or "канал из /settings")
    head = f"<i>Дайджест №{digest['id']}, {state}, {period}, {target}</i>"
    return f"{head}\n\n{digest_post(digest)}"


def digest_list(digests: list[Json], zone: tzinfo) -> str:
    if not digests:
        return "Дайджестов пока нет. Собрать: /digest"
    lines = ["<b>Дайджесты</b>", ""]
    for digest in digests:
        state = DIGEST_STATUSES.get(digest.get("status") or "", "")
        created = local_time(digest.get("created_at"), zone)
        title = esc(cut(digest.get("title") or "без названия", 60))
        lines.append(f"№{digest['id']} {state}, {created} — {title}")
    return "\n".join(lines)


def job_list(jobs: list[Json], zone: tzinfo) -> str:
    lines = ["<b>Расписание</b>"]
    for job in jobs:
        icon = "🟢" if job.get("enabled") else "⏸"
        planned = local_time(job.get("next_run_at"), zone) if job.get("enabled") else "—"
        lines += [
            "",
            f"{icon} <b>{esc(job['name'])}</b> <code>{esc(job.get('cron') or '')}</code>",
            f"было: {local_time(job.get('last_run_at'), zone)}, будет: {planned}",
        ]
    return "\n".join(
        [*lines, "", "▶ запускает сейчас. Другое время: <code>/jobs имя 0 10 * * 0</code>"]
    )


def media(rows: list[Json]) -> str:
    if not rows:
        return "Файлов пока нет."
    by_type: dict[str, list[str]] = {}
    for row in rows:
        state = MEDIA_STATUSES.get(row["status"], esc(row["status"]))
        by_type.setdefault(row["type"], []).append(f"{state} {number(row['count'])}")
    lines = ["<b>Файлы и ссылки</b>", ""]
    for name, states in by_type.items():
        lines.append(f"{MEDIA_TYPES.get(name, esc(name))}: {', '.join(states)}")
    return "\n".join(lines)


def interest_list(interests: list[Json]) -> str:
    lines = ["<b>Ваши темы</b>"] if interests else ["Тем пока нет."]
    for interest in interests:
        lines += ["", f"<b>{esc(interest['name'])}</b>: {esc(interest.get('description') or '—')}"]
        examples = [("➕", interest.get("positive")), ("➖", interest.get("negative"))]
        for icon, texts in examples:
            lines += [f"{icon} {esc(cut(text, 150))}" for text in texts or []]
    lines += [
        "",
        "<code>/interests имя: описание</code> — добавить или изменить",
        "<code>/interests имя + текст</code> — пример того, что нужно",
        "<code>/interests имя - текст</code> — пример того, что не нужно",
    ]
    return "\n".join(lines)


def settings(body: Json) -> str:
    automatic = body.get("digest_mode") == "auto"
    mode = "сам, если вы не отклонили" if automatic else "только по вашей кнопке"
    tags = ", ".join(body.get("digest_tags") or []) or "все чаты"
    return "\n".join(
        [
            "<b>Настройки дайджеста</b>",
            "",
            f"Канал: {esc(body.get('digest_target') or 'не задан')}",
            f"Публикация: {mode}",
            f"Пунктов: {body.get('digest_top_n')}",
            f"Метки чатов: {esc(tags)}",
            "",
            "Изменить:",
            "<code>/settings target @канал</code>",
            "<code>/settings mode manual</code> или <code>auto</code>",
            "<code>/settings top 7</code>",
            "<code>/settings tags банки, визы</code> (<code>-</code> — все)",
        ]
    )


def alert(payload: Json) -> str:
    details = payload.get("details") or {}
    icon = LEVELS.get(payload.get("level") or "", "⚠️")
    lines = [f"{icon} {esc(cut(payload.get('text') or 'Что-то случилось.', 1500))}"]
    facts = [f"{esc(key)}: {esc(cut(str(value), 100))}" for key, value in details.items()]
    if facts:
        lines += ["", f"<i>{'; '.join(facts[:8])}</i>"]
    return "\n".join(lines)


def login_step(body: Json) -> str:
    """What to do next."""
    step, problem = body.get("step"), body.get("problem") or ""
    reason = LOGIN_PROBLEMS.get(problem, esc(problem))
    if step == "signed_in":
        return "✅ Вход выполнен."
    if step == "password_needed":
        return (
            "Код верный, но на аккаунте стоит облачный пароль. Сюда его не присылайте: "
            "завершите вход на сервере командой <code>hdctl telegram login</code>."
        )
    if step == "code_sent":
        start = f"⚠️ {reason[:1].upper()}{reason[1:]}. " if reason else "Telegram прислал код. "
        return (
            f"{start}Отправьте его <b>с пробелами между цифрами</b>: <code>1 2 3 4 5</code>. "
            "Код, отправленный слитно, Telegram сразу отменит."
        )
    wait = f" ({body['wait_seconds']} с)" if body.get("wait_seconds") else ""
    return f"Не получилось: {reason or 'неизвестная ошибка'}{wait}. Начать заново: /login"
