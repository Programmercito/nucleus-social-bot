from __future__ import annotations

import logging
from datetime import time
from zoneinfo import ZoneInfo

from telegram import InlineKeyboardButton, InlineKeyboardMarkup, Update
from telegram.ext import (
    Application,
    CallbackQueryHandler,
    CommandHandler,
    ContextTypes,
    MessageHandler,
    filters,
)

from sicoes_bot.api import SicoesApi
from sicoes_bot.config import Settings
from sicoes_bot.database import Database
from sicoes_bot.service import NotificationService

logger = logging.getLogger(__name__)
CAREERS_PER_PAGE = 8


def get_service(application: Application) -> NotificationService:
    return application.bot_data["service"]


def main_menu() -> InlineKeyboardMarkup:
    return InlineKeyboardMarkup(
        [
            [InlineKeyboardButton("Elegir carreras", callback_data="menu:careers")],
            [InlineKeyboardButton("Configurar palabras", callback_data="menu:keywords")],
            [InlineKeyboardButton("Ver mis filtros", callback_data="menu:show")],
        ]
    )


async def start(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    context.user_data.pop("awaiting_keywords", None)
    chat_id = update.effective_chat.id
    get_service(context.application).database.ensure_user(chat_id)
    await update.effective_message.reply_text(
        "Hola. Puedes activar filtros por carreras, por palabras o ambos. "
        "Se permiten hasta 4 carreras y 4 palabras.",
        reply_markup=main_menu(),
    )


async def show_filters(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    query = update.callback_query
    await query.answer()
    db = get_service(context.application).database
    chat_id = query.message.chat_id
    careers = [name for _, name in db.selected_careers(chat_id)]
    keywords = db.get_keywords(chat_id)
    text = "Tus filtros actuales:\n"
    text += "\nCarreras: " + (", ".join(careers) if careers else "ninguna")
    text += "\nPalabras: " + (", ".join(keywords) if keywords else "ninguna")
    await query.edit_message_text(text, reply_markup=main_menu())


async def show_careers(query, page: int, context: ContextTypes.DEFAULT_TYPE) -> None:
    db = get_service(context.application).database
    careers = db.get_careers()
    chat_id = query.message.chat_id
    selected = {career_id for career_id, _ in db.selected_careers(chat_id)}
    page_count = max(1, (len(careers) + CAREERS_PER_PAGE - 1) // CAREERS_PER_PAGE)
    page = max(0, min(page, page_count - 1))
    keyboard: list[list[InlineKeyboardButton]] = []
    for index in range(page * CAREERS_PER_PAGE, min((page + 1) * CAREERS_PER_PAGE, len(careers))):
        career_id, name = careers[index]
        marker = "✅ " if career_id in selected else ""
        keyboard.append([InlineKeyboardButton(f"{marker}{name[:55]}", callback_data=f"career:toggle:{index}:{page}")])
    navigation = []
    if page > 0:
        navigation.append(InlineKeyboardButton("⬅️", callback_data=f"career:page:{page - 1}"))
    navigation.append(InlineKeyboardButton(f"{page + 1}/{page_count}", callback_data="career:noop"))
    if page + 1 < page_count:
        navigation.append(InlineKeyboardButton("➡️", callback_data=f"career:page:{page + 1}"))
    keyboard.append(navigation)
    keyboard.append([InlineKeyboardButton("Listo", callback_data="menu:home")])
    await query.edit_message_text(
        f"Elige hasta 4 carreras ({len(selected)}/4). Toca para agregar o quitar:",
        reply_markup=InlineKeyboardMarkup(keyboard),
    )


async def callback_router(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    query = update.callback_query
    data = query.data or ""
    service = get_service(context.application)
    db = service.database
    chat_id = query.message.chat_id
    if data == "menu:careers":
        context.user_data.pop("awaiting_keywords", None)
        await query.answer()
        await show_careers(query, 0, context)
    elif data.startswith("career:page:"):
        await query.answer()
        await show_careers(query, int(data.rsplit(":", 1)[1]), context)
    elif data.startswith("career:toggle:"):
        _, _, index_text, page_text = data.split(":")
        careers = db.get_careers()
        index = int(index_text)
        if index < len(careers):
            try:
                db.toggle_career(chat_id, *careers[index])
            except ValueError as error:
                await query.answer(str(error), show_alert=True)
                await show_careers(query, int(page_text), context)
                return
        await query.answer()
        await show_careers(query, int(page_text), context)
    elif data == "career:noop":
        await query.answer()
        return
    elif data == "menu:keywords":
        await query.answer()
        context.user_data["awaiting_keywords"] = True
        await query.edit_message_text(
            "Escribe hasta 4 palabras o frases separadas por comas. "
            "Esto reemplaza tus palabras anteriores. Usa /cancel para cancelar."
        )
    elif data == "menu:show":
        context.user_data.pop("awaiting_keywords", None)
        await query.answer()
        careers = [name for _, name in db.selected_careers(chat_id)]
        keywords = db.get_keywords(chat_id)
        text = "Tus filtros actuales:\n"
        text += "\nCarreras: " + (", ".join(careers) if careers else "ninguna")
        text += "\nPalabras: " + (", ".join(keywords) if keywords else "ninguna")
        await query.edit_message_text(text, reply_markup=main_menu())
    elif data == "menu:home":
        context.user_data.pop("awaiting_keywords", None)
        await query.answer()
        await query.edit_message_text("¿Qué filtros quieres configurar?", reply_markup=main_menu())


async def save_keywords(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    if not context.user_data.get("awaiting_keywords"):
        return
    raw = update.effective_message.text or ""
    words = list(dict.fromkeys(word.strip() for word in raw.split(",") if word.strip()))
    if not words:
        await update.effective_message.reply_text("Escribe al menos una palabra o frase, separadas por comas.")
        return
    if len(words) > 4:
        await update.effective_message.reply_text("Puedes guardar como máximo 4 palabras o frases. Inténtalo otra vez.")
        return
    service = get_service(context.application)
    service.database.ensure_user(update.effective_chat.id)
    service.database.save_keywords(update.effective_chat.id, words)
    context.user_data.pop("awaiting_keywords", None)
    await update.effective_message.reply_text("Palabras guardadas.", reply_markup=main_menu())


async def cancel(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    context.user_data.pop("awaiting_keywords", None)
    await update.effective_message.reply_text("Configuración cancelada.", reply_markup=main_menu())


async def daily_job(context: ContextTypes.DEFAULT_TYPE) -> None:
    await get_service(context.application).send_matching_notices(context.bot.send_message)


async def post_init(application: Application) -> None:
    service = get_service(application)
    await service.cache_careers_if_needed()
    timezone = ZoneInfo(application.bot_data["settings"].timezone)
    application.job_queue.run_daily(daily_job, time=time(hour=0, minute=0, tzinfo=timezone), name="sicoes-daily")
    logger.info("Daily SICOES check scheduled for midnight (%s)", timezone)


def create_application(settings: Settings | None = None) -> Application:
    settings = settings or Settings.from_env()
    database = Database(settings.database_path)
    service = NotificationService(database, SicoesApi(settings))
    application = Application.builder().token(settings.telegram_bot_token).post_init(post_init).build()
    application.bot_data["settings"] = settings
    application.bot_data["service"] = service
    application.add_handler(CommandHandler("start", start))
    application.add_handler(CommandHandler("cancel", cancel))
    application.add_handler(CallbackQueryHandler(callback_router))
    application.add_handler(MessageHandler(filters.TEXT & ~filters.COMMAND, save_keywords))
    return application


def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s")
    logging.getLogger("httpx").setLevel(logging.WARNING)
    create_application().run_polling()


if __name__ == "__main__":
    main()
