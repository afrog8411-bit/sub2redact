"""Use an installed official Magpie CLI against a loopback-only fake provider."""
import http.server
import json
import os
import pathlib
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time

import urllib.request
import urllib.error

BINARY = shutil.which(sys.argv[1]) if len(sys.argv) > 1 else shutil.which("magpie")
if not BINARY:
    raise SystemExit("Pass an absolute path to the official Magpie binary.")
SECRETS = ("sub2api-fixture-5d71d0@outlook.com", "13800000000", "sk-" + "a1B2c3D4" * 5)
CAPTURED = []


class Upstream(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        try:
            self.wfile.write(b'{"object":"list","data":[]}')
        except BrokenPipeError:
            pass

    def do_POST(self):
        wire = self.rfile.read(int(self.headers["Content-Length"])).decode()
        CAPTURED.append((self.path, wire))
        body = json.loads(wire)
        msg = body["messages"][-1]
        content = msg.get("content") or "fixture-ok"
        if any(value in wire for value in SECRETS):
            print("fixture exposed categories", [i for i, x in enumerate(SECRETS) if x in wire], flush=True)
            self.send_error(422)
            return
        if body.get("stream"):
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            for choice in (
                {"index": 0, "delta": {"role": "assistant", "content": content}, "finish_reason": None},
                {"index": 0, "delta": {}, "finish_reason": "stop"},
            ):
                chunk = {"id": "chatcmpl-test", "object": "chat.completion.chunk",
                         "created": 1, "model": body["model"], "choices": [choice]}
                self.wfile.write(("data: " + json.dumps(chunk) + "\n\n").encode())
                self.wfile.flush()
            self.wfile.write(b"data: [DONE]\n\n")
            return
        reply = {"id": "chatcmpl-test", "object": "chat.completion", "created": 1,
                 "model": body["model"], "choices": [{"index": 0, "finish_reason": "stop",
                 "message": {"role": "assistant", "content": content}}]}
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(reply).encode())


with tempfile.TemporaryDirectory() as home, http.server.ThreadingHTTPServer(
    ("127.0.0.1", 0), Upstream
) as server, socket.socket() as free:
    free.bind(("127.0.0.1", 0))
    port = free.getsockname()[1]
    free.close()
    base = f"http://127.0.0.1:{port}"
    env = dict(os.environ, HOME=home, XDG_CONFIG_HOME=home, XDG_DATA_HOME=home,
               XDG_CACHE_HOME=home, XDG_STATE_HOME=home, MAGPIE_ADDR=f"127.0.0.1:{port}",
               DISABLE_AUTOUPDATER="1")
    config = pathlib.Path(home) / "magpie"
    config.mkdir()
    shutil.copyfile(pathlib.Path(__file__).with_name("settings.json"), config / "settings.json")
    subprocess.run([BINARY, "provider", "add", "fixture", "id=fixture",
                    f"url=http://127.0.0.1:{server.server_port}/v1", "key=fixture-auth",
                    "models=fixture-model"], env=env, check=True, capture_output=True)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    proc = subprocess.Popen([BINARY, "serve"], env=env, stdout=subprocess.DEVNULL,
                            stderr=subprocess.DEVNULL)
    try:
        for _ in range(100):
            try:
                with urllib.request.urlopen(base + "/v1/models", timeout=1):
                    break
            except OSError:
                if proc.poll() is not None:
                    raise RuntimeError("Magpie exited before ready")
                time.sleep(0.1)
        else:
            raise RuntimeError("Magpie did not become ready")
        def invoke(path, body, headers=None):
            headers = headers or {}
            req = urllib.request.Request(base + path, json.dumps(body).encode(),
                                         {"Authorization": "Bearer magpie", "Content-Type": "application/json", **headers})
            with urllib.request.urlopen(req, timeout=20) as reply:
                return reply.headers["Content-Type"], reply.read().decode()

        for stream in (False, True):
            body = {"model": "fixture/fixture-model", "stream": stream, "messages": [
                {"role": "user", "content": "Email: %s, phone: %s, API_KEY=%s" % SECRETS}]}
            req = urllib.request.Request(base + "/v1/chat/completions", json.dumps(body).encode(),
                                         {"Authorization": "Bearer magpie", "Content-Type": "application/json"})
            with urllib.request.urlopen(req, timeout=15) as reply:
                output = reply.read().decode()
                if stream:
                    assert "text/event-stream" in reply.headers["Content-Type"]
                    assert "[DONE]" in output
                assert all(value in output for value in SECRETS), "echo restoration failed"
        model = "fixture/fixture-model"
        prompt = "Email: %s, phone: %s, API_KEY=%s" % SECRETS
        _, responses = invoke("/v1/responses", {"model": model, "input": prompt})
        assert json.loads(responses)["object"] == "response"
        assert all(value in responses for value in SECRETS)
        _, messages = invoke("/v1/messages", {"model": model, "max_tokens": 256, "messages": [
            {"role": "user", "content": prompt}
        ]}, {"anthropic-version": "2023-06-01"})
        assert json.loads(messages)["type"] == "message"
        assert all(value in messages for value in SECRETS)
        _, result = invoke("/v1/chat/completions", {"model": model, "messages": [
            {"role": "user", "content": "Check the tool result"},
            {"role": "assistant", "tool_calls": [{"id": "call_fixture", "type": "function",
                "function": {"name": "fixture_lookup", "arguments": "{}"}}]},
            {"role": "tool", "tool_call_id": "call_fixture", "content": prompt}
        ]})
        wire = json.loads(CAPTURED[-1][1])
        assert wire["messages"][-1]["tool_call_id"] == "call_fixture"
        assert wire["messages"][-2]["tool_calls"][0]["function"]["name"] == "fixture_lookup"
        assert all(value in result for value in SECRETS)
        assert len(CAPTURED) == 5
        assert all(path == "/v1/chat/completions" and not any(x in wire for x in SECRETS)
                   for path, wire in CAPTURED)
        settings = config / "settings.json"
        blocked_config = json.loads(settings.read_text())
        blocked_config["redactActions"] = {"API_KEY": "block"}
        candidate = config / "settings.tmp.json"
        candidate.write_text(json.dumps(blocked_config))
        candidate.replace(settings)
        try:
            invoke("/v1/chat/completions", {"model": model, "messages": [
                {"role": "user", "content": prompt}
            ]})
        except urllib.error.HTTPError as exc:
            assert exc.code == 400
            error = exc.read().decode()
            assert "Nothing was sent" in error
            assert not any(value in error for value in SECRETS)
        else:
            raise AssertionError("Block policy unexpectedly allowed forwarding")
        assert len(CAPTURED) == 5, "Blocked request reached upstream"
        print("PASS: Chat JSON/SSE, Responses and Messages over Chat bridge, tool result, policy block with zero egress")
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
        server.shutdown()
