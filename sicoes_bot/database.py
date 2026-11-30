from __future__ import annotations

import json
import sqlite3
from pathlib import Path
from typing import Any


class Database:
    def __init__(self, path: Path) -> None:
        self.path = path
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self.initialize()

    def connect(self) -> sqlite3.Connection:
        connection = sqlite3.connect(self.path)
        connection.row_factory = sqlite3.Row
        connection.execute("PRAGMA foreign_keys = ON")
        return connection

    def initialize(self) -> None:
        with self.connect() as connection:
            connection.executescript(
                """
                CREATE TABLE IF NOT EXISTS users (
                    chat_id INTEGER PRIMARY KEY,
                    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
                );
                CREATE TABLE IF NOT EXISTS careers (
                    career_id TEXT PRIMARY KEY,
                    name TEXT NOT NULL
                );
                CREATE TABLE IF NOT EXISTS app_state (
                    key TEXT PRIMARY KEY,
                    value TEXT NOT NULL
                );
                CREATE TABLE IF NOT EXISTS selected_careers (
                    chat_id INTEGER NOT NULL REFERENCES users(chat_id) ON DELETE CASCADE,
                    career_id TEXT NOT NULL,
                    name TEXT NOT NULL,
                    PRIMARY KEY (chat_id, career_id)
                );
                CREATE TABLE IF NOT EXISTS keywords (
                    chat_id INTEGER NOT NULL REFERENCES users(chat_id) ON DELETE CASCADE,
                    keyword TEXT NOT NULL,
                    PRIMARY KEY (chat_id, keyword)
                );
                CREATE TABLE IF NOT EXISTS sent_notifications (
                    chat_id INTEGER NOT NULL REFERENCES users(chat_id) ON DELETE CASCADE,
                    notice_id TEXT NOT NULL,
                    sent_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
                    PRIMARY KEY (chat_id, notice_id)
                );
                """
            )

    def ensure_user(self, chat_id: int) -> None:
        with self.connect() as connection:
            connection.execute("INSERT OR IGNORE INTO users(chat_id) VALUES (?)", (chat_id,))

    def careers_cached(self) -> bool:
        with self.connect() as connection:
            return connection.execute(
                "SELECT 1 FROM app_state WHERE key = 'careers_loaded'"
            ).fetchone() is not None

    def get_careers(self) -> list[tuple[str, str]]:
        with self.connect() as connection:
            rows = connection.execute(
                "SELECT career_id, name FROM careers ORDER BY name COLLATE NOCASE"
            ).fetchall()
        return [(row["career_id"], row["name"]) for row in rows]

    def save_careers(self, careers: list[tuple[str, str]]) -> None:
        with self.connect() as connection:
            connection.execute("DELETE FROM careers")
            connection.executemany(
                "INSERT INTO careers(career_id, name) VALUES (?, ?)", careers
            )
            connection.execute(
                "INSERT OR REPLACE INTO app_state(key, value) VALUES ('careers_loaded', CURRENT_TIMESTAMP)"
            )

    def selected_careers(self, chat_id: int) -> list[tuple[str, str]]:
        with self.connect() as connection:
            rows = connection.execute(
                "SELECT career_id, name FROM selected_careers WHERE chat_id = ? ORDER BY name COLLATE NOCASE",
                (chat_id,),
            ).fetchall()
        return [(row["career_id"], row["name"]) for row in rows]

    def toggle_career(self, chat_id: int, career_id: str, name: str) -> bool:
        """Toggle a career; return True when selected and False when removed."""
        with self.connect() as connection:
            existing = connection.execute(
                "SELECT 1 FROM selected_careers WHERE chat_id = ? AND career_id = ?",
                (chat_id, career_id),
            ).fetchone()
            if existing:
                connection.execute(
                    "DELETE FROM selected_careers WHERE chat_id = ? AND career_id = ?",
                    (chat_id, career_id),
                )
                return False
            count = connection.execute(
                "SELECT COUNT(*) FROM selected_careers WHERE chat_id = ?", (chat_id,)
            ).fetchone()[0]
            if count >= 4:
                raise ValueError("You can select up to four careers.")
            connection.execute(
                "INSERT INTO selected_careers(chat_id, career_id, name) VALUES (?, ?, ?)",
                (chat_id, career_id, name),
            )
            return True

    def save_keywords(self, chat_id: int, words: list[str]) -> None:
        with self.connect() as connection:
            connection.execute("DELETE FROM keywords WHERE chat_id = ?", (chat_id,))
            connection.executemany(
                "INSERT INTO keywords(chat_id, keyword) VALUES (?, ?)",
                [(chat_id, word) for word in words],
            )

    def get_keywords(self, chat_id: int) -> list[str]:
        with self.connect() as connection:
            rows = connection.execute(
                "SELECT keyword FROM keywords WHERE chat_id = ? ORDER BY keyword COLLATE NOCASE",
                (chat_id,),
            ).fetchall()
        return [row["keyword"] for row in rows]

    def has_sent(self, chat_id: int, notice_id: str) -> bool:
        with self.connect() as connection:
            return connection.execute(
                "SELECT 1 FROM sent_notifications WHERE chat_id = ? AND notice_id = ?",
                (chat_id, notice_id),
            ).fetchone() is not None

    def mark_sent(self, chat_id: int, notice_id: str) -> None:
        with self.connect() as connection:
            connection.execute(
                "INSERT OR IGNORE INTO sent_notifications(chat_id, notice_id) VALUES (?, ?)",
                (chat_id, notice_id),
            )

    def user_ids(self) -> list[int]:
        with self.connect() as connection:
            return [row[0] for row in connection.execute("SELECT chat_id FROM users")]


def json_value(value: Any) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True)
