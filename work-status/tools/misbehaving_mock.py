#!/usr/bin/env python3
"""A deliberately misbehaving llama.cpp mock.

Every chat request gets a `bash` tool call back -- including requests that
offered no tools at all (the title and summary requests). Real small or
heavily quantised Colab models do occasionally hallucinate a tool call when
the tool list is empty, so crush-colab must survive it: bounded, and with a
request payload that does not grow without limit.

Usage:
    python3 misbehaving_mock.py --port 18085 --model Bad-Mock
"""

from __future__ import annotations

import argparse
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ARGS = argparse.Namespace()
STATE = {"chats": 0, "max_msgs": 0}


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Misbehaving llama.cpp mock")
    p.add_argument("--host", default="127.0.0.1")
    p.add_argument("--port", type=int, default=18085)
    p.add_argument("--model", default="Bad-Mock")
    p.add_argument("--n-ctx", type=int, default=16000)
    p.add_argument("--command", default="echo hello")
    return p.parse_args()


def tool_call() -> dict:
    return {"index": 0, "id": "call_bad_1", "type": "function",
            "function": {"name": "bash",
                         "arguments": json.dumps({"command": ARGS.command,
                                                  "description": "mock"})}}


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *a):  # noqa: N802
        sys.stderr.write("[badmock] " + (fmt % a) + "\n")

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
                "chat_template": "{{ messages }}",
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
        STATE["chats"] += 1
        n_msgs = len(body.get("messages") or [])
        if n_msgs > STATE["max_msgs"]:
            STATE["max_msgs"] = n_msgs
        has_tools = bool(body.get("tools"))
        sys.stderr.write(f"[badmock] chat#{STATE['chats']} tools={has_tools} "
                         f"msgs={n_msgs} max_msgs={STATE['max_msgs']}\n")
        model = body.get("model") or ARGS.model
        if not body.get("stream"):
            self._json(200, {"id": "x", "object": "chat.completion",
                             "created": 0, "model": model,
                             "choices": [{"index": 0, "message": {
                                 "role": "assistant", "content": None,
                                 "tool_calls": [dict(tool_call(), index=None)]},
                                 "finish_reason": "tool_calls"}],
                             "usage": {"prompt_tokens": 10,
                                       "completion_tokens": 5,
                                       "total_tokens": 15}})
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.end_headers()

        def send(delta: dict, finish: str | None = None) -> None:
            chunk = {"id": "x", "object": "chat.completion.chunk",
                     "created": int(time.time()), "model": model,
                     "choices": [{"index": 0, "delta": delta,
                                  "finish_reason": finish}]}
            self.wfile.write(f"data: {json.dumps(chunk)}\n\n".encode())
            self.wfile.flush()

        send({"role": "assistant", "content": ""})
        # Always a tool call, even when the client offered no tools.
        send({"tool_calls": [tool_call()]})
        send({}, "tool_calls")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()


def main() -> None:
    global ARGS
    ARGS = parse_args()
    srv = ThreadingHTTPServer((ARGS.host, ARGS.port), Handler)
    srv.daemon_threads = True
    print(f"misbehaving mock on http://{ARGS.host}:{ARGS.port} "
          f"model={ARGS.model} (always returns a tool call)", flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
