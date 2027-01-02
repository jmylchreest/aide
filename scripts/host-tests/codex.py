"""Exercise real Codex hooks in the offline, disposable host-test container."""
import http.server
import json
from pathlib import Path
import re
import subprocess
import tempfile
import threading
import time


def check_overlay(home, env, installer):
    """Codex validates trusted project TOML before loading plugin transports."""
    user = Path(env["CODEX_HOME"]) / "config.toml"
    original = user.read_bytes()
    with tempfile.TemporaryDirectory(dir=home) as directory:
        project = Path(directory)
        (project / ".git").mkdir()
        config = project / ".codex/config.toml"
        config.parent.mkdir()
        overlay = '[mcp_servers.aide.env]\nAIDE_CODE_WATCH = "1"\n'
        trusted = original + f'\n[projects.{json.dumps(directory)}]\ntrust_level="trusted"\n'.encode()
        def check(argv, error=None):
            result = subprocess.run(argv, cwd=project, env=env, capture_output=True, text=True, timeout=60)
            if error is None:
                result.check_returncode()
            elif not result.returncode or error not in result.stderr + result.stdout:
                raise RuntimeError(f"Expected {error}: {result}")
        try:
            user.write_bytes(trusted)
            listing = ["codex", "plugin", "marketplace", "list"]
            check(listing)
            config.write_text(overlay)
            check(listing, "invalid transport")
            check(installer, "[mcp_servers.aide.env]")
            if (config.read_text() != overlay or user.read_bytes() != trusted or
                    any((p.parent / "hooks.json").exists() for p in (config, user))):
                raise RuntimeError("Orphaned overlay changed during install")
            user.write_bytes(trusted + b'\n[mcp_servers.aide]\ncommand="bunx"\n')
            check(listing)
            user.write_bytes(trusted)
            config.unlink()
            check(listing)
        finally:
            user.write_bytes(original)


# The loopback service provides model responses only. Codex chooses which
# handlers to run, applies each patch, executes Bash and builds the next input.
MODEL = dict(
    slug="fixture", display_name="fixture", shell_type="unified_exec",
    apply_patch_tool_type="freeform", priority=1, visibility="list",
    supported_in_api=True, base_instructions="Run the fixture.",
    supported_reasoning_levels=[], default_reasoning_level="medium",
    supports_reasoning_summaries=False, support_verbosity=False,
    truncation_policy={"mode": "tokens", "limit": 8192},
    supports_parallel_tool_calls=False, experimental_supported_tools=[],
)
GUARD = 'File "existing.ts" already exists.'
COMMENT = "[aide:comment-checker] Detected 2 potentially unnecessary comments in existing.ts."
CONTEXT = "[aide:context] This file is"
SEARCH = '[aide:code-index] Symbol definitions matching "MySymbol"'
STEPS = [
    ("*** Add File: existing.ts\n+export const value = 1", GUARD),
    ("*** Update File: existing.ts\n@@\n+// Set the value\n+// Return the value\n export const value = 1", COMMENT),
    ("*** Update File: existing.ts\n@@\n-// Set the value\n-// Return the value\n"
     "-export const value = 1\n+export const value = 2", None),
    ("cat existing.ts", None),
    ("cat large.ts", CONTEXT),
    ("rg MySymbol", SEARCH),
]


def next_item(i):
    if i == len(STEPS):
        return dict(type="message", id="msg_done", role="assistant", status="completed",
                    content=[dict(type="output_text", text="Done", annotations=[])])
    action, _ = STEPS[i]
    if action.startswith("***"):
        return dict(type="custom_tool_call", id=f"ctc_{i}", call_id=f"call_{i}", name="apply_patch",
                    status="completed", input=f"*** Begin Patch\n{action}\n*** End Patch")
    return dict(type="function_call", id=f"fc_{i}", call_id=f"call_{i}", name="exec_command",
                status="completed", arguments=json.dumps({"cmd": action, "login": False}))


class Responses(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        i = len(self.server.inputs)
        if self.path != "/v1/responses" or i > len(STEPS):
            return self.send_error(400)
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.inputs.append("\n".join(
            part.get("text", "") for item in body["input"] if item["type"] == "message"
            for part in item["content"]
        ))
        item = next_item(i)
        response = dict(object="response", id=f"resp_{i}", created_at=int(time.time()),
                        model="fixture", status="in_progress", output=[])
        frames = [
            dict(type="response.created", response=response),
            dict(type="response.output_item.done", output_index=0, item=item),
            dict(type="response.completed", response=dict(response, status="completed", output=[item],
                 usage=dict(input_tokens=0, output_tokens=0, total_tokens=0))),
        ]
        data = "".join(f"event: {f['type']}\ndata: {json.dumps(dict(f, sequence_number=j))}\n\n"
                       for j, f in enumerate(frames)).encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def verify_turn(server, thread, inputs):
    # The network-disabled container supplies isolation. Nested bubblewrap
    # cannot create user namespaces under the container's seccomp policy.
    server.call("turn/start", {"threadId": thread, "sandboxPolicy": {"type": "externalSandbox"},
                "input": [{"type": "text", "text": "Exercise the test files and report Done."}]})
    deadline = time.monotonic() + 90
    actions = []
    events = set()
    while time.monotonic() < deadline:
        msg = server.messages.get(timeout=max(0.1, deadline - time.monotonic()))
        if isinstance(msg, Exception):
            raise msg
        method = msg.get("method")
        params = msg.get("params", {})
        if method == "error" or "id" in msg:
            raise RuntimeError(msg)
        if method == "hook/completed":
            hook = params["run"]
            if hook["status"] != "completed":
                raise RuntimeError(hook)
            events.add(hook["eventName"])
        if method == "item/completed":
            item = params["item"]
            if item["type"] in ("fileChange", "commandExecution"):
                if item["status"] != "completed" or item.get("exitCode", 0) != 0:
                    raise RuntimeError(str(item)[:1200])
                actions.append(item["type"])
        if method == "turn/completed":
            if params["turn"]["status"] != "completed":
                raise RuntimeError(params["turn"]["error"])
            break
    else:
        raise TimeoutError("Codex turn did not complete")
    if not {"userPromptSubmit", "preToolUse", "postToolUse", "stop"} <= events:
        raise RuntimeError(f"Missing Codex lifecycle events, observed {sorted(events)}")
    if actions != ["fileChange"] * 3 + ["commandExecution"] * 3 or len(inputs) != len(STEPS) + 1:
        raise RuntimeError((actions, len(inputs)))
    if "<aide-context>" not in inputs[0]:
        raise RuntimeError("Session startup context missing in first Codex request")
    for i, (action, expected) in enumerate(STEPS):
        # The Responses request replays previous messages. Count only fresh
        # advice and reject a repeated warning on a deletion or a small read.
        for marker in (GUARD, COMMENT, CONTEXT, SEARCH):
            delta = inputs[i + 1].count(marker) - inputs[i].count(marker)
            if delta != int(marker == expected):
                raise RuntimeError(f"{action}: expected {expected!r}, got {delta} additional {marker!r}")


def check_trust(server, expected, scope):
    [report] = server.call("hooks/list", scope)["data"]
    actual = report["hooks"]
    if (report["errors"] or sorted(h["key"] for h in actual) != sorted(h["key"] for h in expected)
            or any(not h["enabled"] or h["trustStatus"] != "trusted" for h in actual)):
        raise RuntimeError(report["errors"], [(h["key"], h["trustStatus"]) for h in actual])


def lifecycle(MCP, run, launcher, profile, env, hooks):
    if not profile.resolve().is_relative_to(Path("/home/node")) or not Path("/candidate/aide").is_file():
        raise RuntimeError("Expected the isolated host-test container")
    project = profile / "project"
    (project / ".aide").mkdir(parents=True, exist_ok=True)
    env = dict(env, HOME=str(profile), CODEX_HOME=str(profile / ".codex"),
               AIDE_PROJECT_ROOT=str(project), AIDE_CODE_WATCH="1")
    # Only hash-pin the exact AIDE registrations already checked by the
    # caller, and only in the test container's throwaway Codex profile.
    with (profile / ".codex/config.toml").open("a") as config:
        for h in hooks:
            # Codex 0.180's review UI stores separate hashes for the handler
            # and the plugin bundle. Loose development hooks only have one.
            handler, _, content = h["currentHash"].partition("/")
            if (not h["enabled"] or h["trustStatus"] != "untrusted" or
                    bool(content) != (h["source"] == "plugin") or
                    not re.fullmatch("sha256:[0-9a-f]{64}(/sha256:[0-9a-f]{64})?", h["currentHash"])):
                raise RuntimeError(h)
            config.write(f'\n[hooks.state.{json.dumps(h["key"])}]\ntrusted_hash="{handler}"\n')
            if content:
                config.write(f'trusted_content_hash={json.dumps(content)}\n')
    existing = project / "existing.ts"
    existing.write_text("export const value = 0\n")
    (project / "large.ts").write_text("export function MySymbol() { return 42 }\n" + "// padding\n" * 500)
    run("/candidate/aide", "code", "index", ".", cwd=project, env=env)
    catalog = profile / "fixture.json"
    catalog.write_text(json.dumps({"models": [MODEL]}))
    with http.server.HTTPServer(("127.0.0.1", 0), Responses) as api:
        api.inputs = []
        threading.Thread(target=api.serve_forever, daemon=True).start()
        settings = {
            "model_catalog_json": str(catalog), "model": "fixture", "model_provider": "fixture",
            "model_providers.fixture.name": "fixture", "model_providers.fixture.wire_api": "responses",
            "model_providers.fixture.base_url": f"http://127.0.0.1:{api.server_port}/v1",
            "model_providers.fixture.requires_openai_auth": False,
            "model_providers.fixture.supports_websockets": False,
            "model_providers.fixture.request_max_retries": 0, "model_providers.fixture.stream_max_retries": 0,
            "web_search": "disabled", "analytics.enabled": False, "check_for_update_on_startup": False,
        }
        command = [*launcher, "app-server"]
        for name, value in settings.items():
            command.extend(["-c", name + "=" + json.dumps(value)])
        log = profile / "turn.log"
        server = MCP(command, project, env, log)
        try:
            server.call("initialize", {"clientInfo": {"name": "aide-turn", "version": "1.0.0"},
                                       "capabilities": {"experimentalApi": True}})
            server.send({"jsonrpc": "2.0", "method": "initialized"})
            check_trust(server, hooks, {"cwds": [str(project)]})
            result = server.call("thread/start", {"cwd": str(project), "ephemeral": True,
                                 "modelProvider": "fixture", "model": "fixture", "useSearchMcp": False})
            if result["modelProvider"] != "fixture":
                raise RuntimeError("Unexpected Codex provider")
            thread = result["thread"]["id"]
            check_trust(server, hooks, {"threadId": thread})
            verify_turn(server, thread, api.inputs)
            if existing.read_text() != "export const value = 2\n":
                raise RuntimeError("Codex patches were not applied")
            print("Codex verified session, prompt, native patch, cat, rg and stop hooks", flush=True)
        except Exception:
            print(log.read_text()[-1400:], flush=True)
            raise
        finally:
            server.close()
            api.shutdown()
