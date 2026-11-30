"""Run the same daily notification scan once, e.g. from Windows Task Scheduler or cron."""

from __future__ import annotations

import asyncio
import logging

from telegram import Bot

from sicoes_bot.api import SicoesApi
from sicoes_bot.config import Settings
from sicoes_bot.database import Database
from sicoes_bot.service import NotificationService


async def run() -> None:
    settings = Settings.from_env()
    service = NotificationService(Database(settings.database_path), SicoesApi(settings))
    async with Bot(settings.telegram_bot_token) as bot:
        await service.send_matching_notices(bot.send_message)


def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s")
    asyncio.run(run())


if __name__ == "__main__":
    main()
