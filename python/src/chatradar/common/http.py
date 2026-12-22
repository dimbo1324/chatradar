"""The client of control-api and agent."""

from typing import Any, Self

import httpx


class ApiError(Exception):
    """An error answer of our own service, or `unavailable` when there was no answer."""

    def __init__(self, code: str, message: str = "", status: int = 0) -> None:
        super().__init__(code)
        self.code = code
        self.message = message
        self.status = status


class ApiClient:
    def __init__(self, base_url: str, token: str, actor: str = "system") -> None:
        self._actor = actor
        self._client = httpx.AsyncClient(
            base_url=base_url.rstrip("/"),
            headers={"Authorization": f"Bearer {token}"},
            timeout=httpx.Timeout(20, connect=5),
        )

    async def __aenter__(self) -> Self:
        return self

    async def __aexit__(self, *_: object) -> None:
        await self._client.aclose()

    async def call(
        self,
        method: str,
        path: str,
        *,
        json: Any = None,
        params: dict[str, Any] | None = None,
        actor: str | None = None,
        timeout: float = 20,
    ) -> Any:
        try:
            response = await self._client.request(
                method,
                path,
                json=json,
                params=params,
                headers={"X-Actor": actor or self._actor},
                timeout=httpx.Timeout(timeout, connect=5),
            )
        except httpx.HTTPError as error:
            raise ApiError("unavailable") from error
        try:
            body = response.json() if response.content else None
        except ValueError:
            body = None
        if response.is_success:
            return body
        details = body if isinstance(body, dict) else {}
        raise ApiError(
            str(details.get("code") or "unexpected_answer"),
            str(details.get("message") or ""),
            response.status_code,
        )
