from __future__ import annotations

import hashlib
import json
import logging
import unicodedata
from typing import Any, Awaitable, Callable

from sicoes_bot.api import SicoesApi
from sicoes_bot.database import Database

logger = logging.getLogger(__name__)
Sender = Callable[..., Awaitable[Any]]


def normalize_text(value: str) -> str:
    decomposed = unicodedata.normalize("NFKD", value.casefold())
    return " ".join("".join(c for c in decomposed if not unicodedata.combining(c)).split())


def notice_id(notice: dict[str, Any]) -> str:
    for key in ("id", "uuid", "codigo", "code", "numero", "nro"):
        if notice.get(key) is not None:
            return str(notice[key])
    canonical = json.dumps(notice, ensure_ascii=False, sort_keys=True, default=str)
    return hashlib.sha256(canonical.encode("utf-8")).hexdigest()


def notice_text(notice: dict[str, Any]) -> str:
    return normalize_text(json.dumps(notice, ensure_ascii=False, default=str))


def matches_notice(
    notice: dict[str, Any], careers: list[tuple[str, str]], keywords: list[str]
) -> bool:
    content = notice_text(notice)
    return any(normalize_text(name) in content for _, name in careers) or any(
        normalize_text(word) in content for word in keywords
    )


def format_notice(notice: dict[str, Any]) -> str:
    title = next(
        (str(notice[key]).strip() for key in ("title", "titulo", "nombre", "objeto", "descripcion", "description") if notice.get(key)),
        "Convocatoria SICOES",
    )
    code = next((str(notice[key]) for key in ("codigo", "code", "numero", "id") if notice.get(key)), None)
    entity = next((str(notice[key]) for key in ("entidad", "institution", "institucion", "convocante") if notice.get(key)), None)
    deadline = next((str(notice[key]) for key in ("fecha_limite", "fechaLimite", "deadline", "fecha_cierre") if notice.get(key)), None)
    link = next((str(notice[key]) for key in ("url", "link", "enlace", "url_convocatoria") if notice.get(key)), None)
    lines = [f"📢 {title}"]
    if code:
        lines.append(f"Código: {code}")
    if entity:
        lines.append(f"Entidad: {entity}")
    if deadline:
        lines.append(f"Fecha límite: {deadline}")
    if link:
        lines.append(f"Enlace: {link}")
    return "\n".join(lines)


class NotificationService:
    def __init__(self, database: Database, api: SicoesApi) -> None:
        self.database = database
        self.api = api

    async def cache_careers_if_needed(self) -> None:
        if self.database.careers_cached():
            logger.info("Using careers cached in SQLite")
            return
        careers = await self.api.fetch_careers()
        self.database.save_careers(careers)
        logger.info("Cached %s careers in SQLite", len(careers))

    async def send_matching_notices(self, send_message: Sender) -> int:
        notices = await self.api.fetch_opportunities()
        sent_count = 0
        for chat_id in self.database.user_ids():
            careers = self.database.selected_careers(chat_id)
            keywords = self.database.get_keywords(chat_id)
            if not careers and not keywords:
                continue
            # A set here avoids sending the same notice twice when both filters match it.
            pending: dict[str, dict[str, Any]] = {}
            for notice in notices:
                if matches_notice(notice, careers, keywords):
                    identifier = notice_id(notice)
                    if not self.database.has_sent(chat_id, identifier):
                        pending[identifier] = notice
            for identifier, notice in pending.items():
                try:
                    await send_message(chat_id=chat_id, text=format_notice(notice))
                except Exception:
                    logger.exception("Could not send notice %s to chat %s", identifier, chat_id)
                    continue
                self.database.mark_sent(chat_id, identifier)
                sent_count += 1
        logger.info("Sent %s new matching notices", sent_count)
        return sent_count
