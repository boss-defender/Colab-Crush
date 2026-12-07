#!/usr/bin/env python3
"""Mock llama.cpp server (the thing that runs on Colab behind the Cloudflare tunnel).

Speaks enough of llama-server's API for crush-colab to be tested end to end
without a GPU:

    GET  /health                  -> {"status":"ok"}
    GET  /v1/models               -> OpenAI model list
    GET  /props                   -> llama.cpp props (n_ctx, chat template, ...)
    POST /v1/chat/completions     -> SSE stream, native tool calls, reasoning

Deliberately supports the awkward cases we must handle:

  --model NAME          model id reported by /v1/models
  --n-ctx N             context window reported by /props
  --efforts LIST        comma list of reasoning tiers ("" = none at all)
  --vision              advertise an mmproj (accepts image parts)
  --tools {none,auto}   whether client tools are echoed back as tool_calls
  --delay SECONDS       artificial first-token latency
  --ttfb-fail           accept connections but never answer (dead tunnel)
  --fail-after N        fail (503) after N successful requests
  --auth-token TOKEN    require Authorization: Bearer TOKEN

Usage:
    python3 mock_llama_server.py --port 8080 --model Qwen4-35B-A3B-Uncensored
"""

from __future__ import annotations

import argparse
import json
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ARGS = argparse.Namespace()
STATE = {"requests": 0, "chats": 0, "context_errors": 0, "lock": threading.Lock()}


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Mock llama.cpp server for crush-colab tests")
    p.add_argument("--host", default="127.0.0.1")
    p.add_argument("--port", type=int, default=8080)
    p.add_argument("--model", default="Mock-Qwen4-35B-A3B-Uncensored-AD-IQ2_XS")
    p.add_argument("--n-ctx", type=int, default=131072)
    p.add_argument("--efforts", default="low,medium,high,xhigh",
                   help="comma list of reasoning tiers exposed; empty string = model has none")
    p.add_argument("--vision", action="store_true", help="advertise mmproj / image support")
    p.add_argument("--tools", choices=["auto", "none"], default="auto",
                   help="auto = emit tool_calls when the client sends tools")
    p.add_argument("--delay", type=float, default=0.0, help="seconds before the first token")
    p.add_argument("--ttfb-fail", action="store_true", help="never answer (simulates a dead tunnel)")
    p.add_argument("--fail-after", type=int, default=0, help="return 503 after N requests")
    p.add_argument("--context-error-after", type=int, default=0,
                   help="return a 400 context-window error on chat request N (1-based), then answer normally")
    p.add_argument("--auth-token", default="", help="require this bearer token")
    p.add_argument("--reasoning", action="store_true", default=True,
                   help="emit reasoning_content deltas (default on)")
    p.add_argument("--no-reasoning", dest="reasoning", action="store_false")
    return p.parse_args()


def tool_call_for(body: dict) -> dict | None:
    """If the client offered tools, call the first one with plausible arguments."""
    tools = body.get("tools") or []
    if ARGS.tools == "none" or not tools:
        return None
    fn = (tools[0].get("function") or {})
    name = fn.get("name") or "unknown_tool"
    # Give the bash tool a harmless command so the harness can watch it run.
    # `description` is required by crush's bash tool (alongside `command`), so a
    # call without it is rejected by schema validation before anything runs.
    if name in {"bash", "shell", "execute_command"}:
        args = {"command": "echo mock-tool-ok",
                "description": "mock tool call"}
    else:
        args = {}
        props = ((fn.get("parameters") or {}).get("properties") or {})
        for key, spec in props.items():
            t = spec.get("type")
            if t == "string":
                args[key] = "."
            elif t in ("integer", "number"):
                args[key] = 1
            elif t == "boolean":
                args[key] = True
    return {"id": "call_mock_1", "type": "function",
            "function": {"name": name, "arguments": json.dumps(args)}}


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *a):  # keep test output readable
        sys.stderr.write("[mock-llama] " + (fmt % a) + "\n")

    # --- helpers ------------------------------------------------------------
    def _json(self, code: int, payload: dict) -> None:
        raw = json.dumps(payload).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def _authorized(self) -> bool:
        if not ARGS.auth_token:
            return True
        got = self.headers.get("Authorization", "")
        return got.strip() == f"Bearer {ARGS.auth_token}"

    def _over_budget(self) -> bool:
        with STATE["lock"]:
            STATE["requests"] += 1
            n = STATE["requests"]
        return ARGS.fail_after and n > ARGS.fail_after

    # --- routes -------------------------------------------------------------
    def do_GET(self) -> None:  # noqa: N802
        path = self.path.split("?", 1)[0].rstrip("/") or "/"
        if path == "/health":
            self._json(200, {"status": "ok"})
            return
        if path in ("/v1/models", "/models"):
            if not self._authorized():
                self._json(401, {"error": {"message": "unauthorized"}})
                return
            self._json(200, {"object": "list", "data": [
                {"id": ARGS.model, "object": "model", "created": int(time.time()),
                 "owned_by": "llamacpp"}]})
            return
        if path in ("/props", "/v1/props"):
            efforts = [e for e in ARGS.efforts.split(",") if e]
            self._json(200, {
                "default_generation_settings": {"n_ctx": ARGS.n_ctx, "temperature": 0.8},
                "total_slots": 1,
                "model_path": f"/content/models/{ARGS.model}.gguf",
                "chat_template": "{{ bos_token }}{% for message in messages %}{{ message['role'] }}"
                                 ": {{ message['content'] }}{% endfor %}",
                "modalities": {"vision": bool(ARGS.vision), "audio": False},
                "n_ctx": ARGS.n_ctx,
                # Not standard llama.cpp, but harmless and useful for detection.
                "reasoning_effort_levels": efforts,
                "supports_tools": ARGS.tools == "auto",
            })
            return
        self._json(404, {"error": {"message": f"not found: {path}"}})

    def do_POST(self) -> None:  # noqa: N802
        path = self.path.split("?", 1)[0].rstrip("/")
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        try:
            body = json.loads(raw or b"{}")
        except json.JSONDecodeError:
            self._json(400, {"error": {"message": "bad json"}})
            return

        if not self._authorized():
            self._json(401, {"error": {"message": "unauthorized"}})
            return
        if ARGS.ttfb_fail:
            # Hold the connection open like a black-holed tunnel does.
            time.sleep(3600)
            return
        if self._over_budget():
            self._json(503, {"error": {"message": "server busy"}})
            return

        if path in ("/v1/chat/completions", "/chat/completions"):
            self._chat(body)
            return
        self._json(404, {"error": {"message": f"not found: {path}"}})

    # --- chat ---------------------------------------------------------------
    def _chat(self, body: dict) -> None:
        with STATE["lock"]:
            STATE["chats"] += 1
            chat_number = STATE["chats"]
        if ARGS.context_error_after and chat_number == ARGS.context_error_after:
            self._json(400, {"error": {
                "code": 400,
                "message": "request (120000 tokens) exceeds the available context size "
                           "(98304 tokens), try increasing it",
                "type": "invalid_request_error",
            }})
            return

        model = body.get("model") or ARGS.model
        stream = bool(body.get("stream"))
        if ARGS.delay:
            time.sleep(ARGS.delay)
        if not stream:
            self._json(200, self._completion_body(body, model))
            return

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "keep-alive")
        self.end_headers()

        def send(delta: dict, finish: str | None = None) -> None:
            chunk = {"id": "chatcmpl-mock", "object": "chat.completion.chunk",
                     "created": int(time.time()), "model": model,
                     "choices": [{"index": 0, "delta": delta, "finish_reason": finish}]}
            self.wfile.write(f"data: {json.dumps(chunk)}\n\n".encode())
            self.wfile.flush()

        send({"role": "assistant", "content": ""})
        reasoning = body.get("reasoning_effort") or (
            body.get("chat_template_kwargs") or {}).get("enable_thinking")
        if ARGS.reasoning and reasoning not in (None, False, "off", "none"):
            send({"reasoning_content": f"Thinking at effort {reasoning or 'default'}: "})
            send({"reasoning_content": "the mock server is answering with a plan."})
        send({"content": f"mock reply from {model}"})
        call = tool_call_for(body)
        if call:
            send({"tool_calls": [dict(call, index=0)]})
            send({}, "tool_calls")
        else:
            send({}, "stop")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

    def _completion_body(self, body: dict, model: str) -> dict:
        content = f"mock reply from {model}"
        msg: dict = {"role": "assistant", "content": content}
        finish = "stop"
        call = tool_call_for(body)
        if call:
            msg = {"role": "assistant", "content": None, "tool_calls": [call]}
            finish = "tool_calls"
        return {"id": "chatcmpl-mock", "object": "chat.completion",
                "created": int(time.time()), "model": model,
                "choices": [{"index": 0, "message": msg, "finish_reason": finish}],
                "usage": {"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18}}


def main() -> None:
    global ARGS
    ARGS = parse_args()
    srv = ThreadingHTTPServer((ARGS.host, ARGS.port), Handler)
    srv.daemon_threads = True
    print(f"mock llama-server on http://{ARGS.host}:{ARGS.port} model={ARGS.model} "
          f"n_ctx={ARGS.n_ctx} efforts=[{ARGS.efforts}]", flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
