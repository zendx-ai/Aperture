"""Optional bridge to a trusted Freefall text provider. Input and output use pipes."""

import asyncio
import json
import sys

from freefall.config import Config
from freefall.providers import Message, get_provider


async def propose(params):
    class Settings(Config):
        # Never load a workspace config, ambient key or URL override.
        def api_key(self, vendor):
            return params["token"] or None

        def base_url_unchecked(self, vendor):
            return params["base"] or self.base_urls[vendor]

    provider = get_provider(params["provider"], Settings())
    messages = [Message("system", params["instructions"]), Message("user", params["input"])]
    output = ""
    # Freefall may restart or replay a stream. Never join two attempts or
    # execute deltas. Return a complete text proposal for Aperture to check.
    async for part in provider.stream(messages, images=(), tools=(), max_tokens=700):
        if getattr(part, "attempt", 0) or getattr(part, "offset", len(output)) != len(output):
            raise ValueError()
        output += part
        if len(output) > 16384:
            raise ValueError()
    if getattr(provider.timing, "truncated", False):
        raise ValueError()
    text = output.strip()
    fence = chr(96) * 3
    if text.startswith(fence + "json") and text.endswith(fence):
        text = text[7:-3].strip()
    if not text.startswith("{"):
        raise ValueError()
    return text


try:
    request = json.loads(sys.stdin.buffer.read(64 * 1024))
    reply = asyncio.run(propose(request))
    sys.stdout.buffer.write(reply.encode("utf-8"))
except Exception:
    # Suppress upstream diagnostics, which can contain keys or operator text.
    sys.exit(1)
