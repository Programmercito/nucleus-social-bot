from __future__ import annotations

from typing import Any
from urllib.parse import urljoin

import httpx

from sicoes_bot.config import Settings


def unwrap_list(payload: Any, keys: tuple[str, ...]) -> list[Any]:
    if isinstance(payload, list):
        return payload
    if isinstance(payload, dict):
        for key in keys:
            value = payload.get(key)
            if isinstance(value, list):
                return value
    raise ValueError("API response must be a list or contain a list in a known data field")


def normalize_careers(payload: Any) -> list[tuple[str, str]]:
    items = unwrap_list(payload, ("data", "items", "careers", "results"))
    careers: dict[str, str] = {}
    for index, item in enumerate(items):
        if isinstance(item, str):
            career_id, name = item.strip(), item.strip()
        elif isinstance(item, dict):
            name = next(
                (str(item[key]).strip() for key in ("name", "nombre", "career", "carrera", "title") if item.get(key)),
                "",
            )
            career_id = str(
                next((item[key] for key in ("id", "career_id", "codigo", "code") if item.get(key) is not None), name or index)
            )
        else:
            continue
        if name:
            careers[career_id] = name
    if not careers:
        raise ValueError("The careers API returned no usable career names")
    return sorted(careers.items(), key=lambda career: career[1].casefold())


class SicoesApi:
    def __init__(self, settings: Settings) -> None:
        self.settings = settings

    async def _get(self, endpoint: str) -> Any:
        url = urljoin(self.settings.sicoes_api_base_url + "/", endpoint.lstrip("/"))
        async with httpx.AsyncClient(timeout=self.settings.request_timeout_seconds) as client:
            response = await client.get(url)
            response.raise_for_status()
            return response.json()

    async def fetch_careers(self) -> list[tuple[str, str]]:
        return normalize_careers(await self._get(self.settings.careers_endpoint))

    async def fetch_opportunities(self) -> list[dict[str, Any]]:
        items = unwrap_list(
            await self._get(self.settings.sicoes_endpoint),
            ("data", "items", "sicoes", "opportunities", "convocatorias", "results"),
        )
        return [item for item in items if isinstance(item, dict)]
