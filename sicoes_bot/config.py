from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path

from dotenv import load_dotenv


@dataclass(frozen=True)
class Settings:
    telegram_bot_token: str
    sicoes_api_base_url: str
    careers_endpoint: str
    sicoes_endpoint: str
    database_path: Path
    timezone: str
    request_timeout_seconds: float

    @classmethod
    def from_env(cls) -> "Settings":
        load_dotenv()
        token = os.getenv("TELEGRAM_BOT_TOKEN", "").strip()
        base_url = os.getenv("SICOES_API_BASE_URL", "").strip()
        if not token:
            raise ValueError("TELEGRAM_BOT_TOKEN is required in .env")
        if not base_url:
            raise ValueError("SICOES_API_BASE_URL is required in .env")
        return cls(
            telegram_bot_token=token,
            sicoes_api_base_url=base_url.rstrip("/"),
            careers_endpoint=os.getenv("SICOES_CAREERS_ENDPOINT", "/api/careers"),
            sicoes_endpoint=os.getenv("SICOES_OPPORTUNITIES_ENDPOINT", "/api/sicoes"),
            database_path=Path(os.getenv("DATABASE_PATH", "data/sicoes_bot.sqlite3")),
            timezone=os.getenv("TIMEZONE", "America/La_Paz"),
            request_timeout_seconds=float(os.getenv("HTTP_TIMEOUT_SECONDS", "30")),
        )
