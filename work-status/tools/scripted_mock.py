#!/usr/bin/env python3
"""Scripted llama.cpp mock for crush-colab tests.

Unlike mock_llama_server.py (which always calls the first offered tool), this
one follows a script so a full agent loop can be driven deterministically:

    request 1  -> tool_call: bash {"command": "echo mock-tool-ok"}
    request 2+ -> text: "TOOL-RAN-OK"

Endpoints match llama-server: /health, /props, /v1/models,
/v1/chat/completions (SSE).

Usage:
    python3 scripted_mock.py --port 18084 --model Scripted-Mock
"""

from __future__ import annotations

import argparse
import json
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ARGS = argparse.Namespace()
STATE = {"chats": 0, "lock": threading.Lock()}


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Scripted llama.cpp mock")
    p.add_argument("--host", default="127.0.0.1")
    p.add_argument("--port", type=int, default=18084)
    p.add_argument("--model", default="Scripted-Mock")
    p.add_argument("--n-ctx", type=int, default=32768)
    p.add_argument("--command", default="echo mock-tool-ok")
    p.add_argument("--final", default="TOOL-RAN-OK")
    p.add_argument("--rounds", type=int, default=1,
                   help="tool-call rounds to emit before the final answer; "
                        "raise this (with a large --command output) to fill the "
                        "context mid-turn and exercise auto-compaction")
    return p.parse_args()


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *a):  # noqa: N802
        sys.stderr.write("[scripted] " + (fmt % a) + "\n")

    def _json(self, code: int, payload: dict) -> None:
        raw = json.dumps(payload).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self) -> None:  # noqa: N802
        path = self.path.split("?", 1)[0].rstrip("/") or "/"
        if path == "/health":
            self._json(200, {"status": "ok"})
            return
        if path in ("/v1/models", "/models"):
            self._json(200, {"object": "list", "data": [
                {"id": ARGS.model, "object": "model", "created": 0,
                 "owned_by": "llamacpp"}]})
            return
        if path in ("/props", "/v1/props"):
            self._json(200, {
                "default_generation_settings": {"n_ctx": ARGS.n_ctx},
                "n_ctx": ARGS.n_ctx,
                "total_slots": 1,
                "modalities": {"vision": False},
                "chat_template_caps": {"supports_tools": True},
                "chat_template": "{% if enable_thinking %}think{% endif %}"
                                 "{{ messages }}",
            })
            return
        self._json(404, {"error": {"message": f"not found: {path}"}})

    def do_POST(self) -> None:  # noqa: N802
        path = self.path.split("?", 1)[0].rstrip("/")
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        body = json.loads(raw or b"{}")
        if path not in ("/v1/chat/completions", "/chat/completions"):
            self._json(404, {"error": {"message": f"not found: {path}"}})
            return
        with STATE["lock"]:
            STATE["chats"] += 1
            raw_n = STATE["chats"]
        # Only real agent turns carry tools; the title/summary requests do not,
        # so count those separately or the script would be consumed by them.
        has_tools = bool(body.get("tools"))
        if has_tools:
            with STATE["lock"]:
                STATE["turns"] = STATE.get("turns", 0) + 1
                n = STATE["turns"]
        else:
            n = 0
        sys.stderr.write(f"[scripted] chat#{raw_n} tools={has_tools} "
                         f"turn={n} msgs={len(body.get('messages') or [])}\n")
        model = body.get("model") or ARGS.model
        stream = bool(body.get("stream"))
        if not stream:
            self._json(200, self._body(body, model, n))
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "keep-alive")
        self.end_headers()

        def send(delta: dict, finish: str | None = None) -> None:
            chunk = {"id": "chatcmpl-scripted", "object": "chat.completion.chunk",
                     "created": 0, "model": model,
                     "choices": [{"index": 0, "delta": delta,
                                  "finish_reason": finish}]}
            self.wfile.write(f"data: {json.dumps(chunk)}\n\n".encode())
            self.wfile.flush()

        send({"role": "assistant", "content": ""})
        # n is 0 for requests without tools (title/summary), which must get a
        # plain text answer -- never a tool call.
        if 1 <= n <= ARGS.rounds:
            send({"tool_calls": [{"index": 0, "id": "call_scripted_1",
                                  "type": "function",
                                  "function": {"name": "bash",
                                               "arguments": json.dumps(
                                                   {"command": ARGS.command,
                                                    "description": "mock tool call"})}}]})
            send({}, "tool_calls")
        else:
            send({"content": ARGS.final})
            send({}, "stop")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

    def _body(self, body: dict, model: str, n: int) -> dict:
        # n is 0 for requests without tools (title/summary), which must get a
        # plain text answer -- never a tool call.
        if 1 <= n <= ARGS.rounds:
            msg = {"role": "assistant", "content": None,
                   "tool_calls": [{"id": "call_scripted_1", "type": "function",
                                   "function": {"name": "bash",
                                                "arguments": json.dumps(
                                                    {"command": ARGS.command,
                                                     "description": "mock tool call"})}}]}
            finish = "tool_calls"
        else:
            msg = {"role": "assistant", "content": ARGS.final}
            finish = "stop"
        return {"id": "chatcmpl-scripted", "object": "chat.completion",
                "created": 0, "model": model,
                "choices": [{"index": 0, "message": msg,
                             "finish_reason": finish}],
                "usage": {"prompt_tokens": 10, "completion_tokens": 5,
                          "total_tokens": 15}}


def main() -> None:
    global ARGS
    ARGS = parse_args()
    srv = ThreadingHTTPServer((ARGS.host, ARGS.port), Handler)
    srv.daemon_threads = True
    print(f"scripted mock on http://{ARGS.host}:{ARGS.port} "
          f"model={ARGS.model}", flush=True)
    srv.serve_forever()


if __name__ == "__main__":
    main()
