"""Check V2 lifecycle hooks through a real, isolated OpenCode API server."""

import base64
import json
import os
from pathlib import Path
import secrets
import sqlite3
import subprocess
import sys
import time
import urllib.error
import urllib.request


def eventually(check, message):
    for _ in range(100):
        if check():
            return
        time.sleep(0.1)
    raise AssertionError(message)


def main(opencode, aide):
    project = Path.cwd()
    password = secrets.token_urlsafe(24)
    token = base64.b64encode(f"opencode:{password}".encode()).decode()
    env = {**os.environ, "OPENCODE_PASSWORD": password, "AIDE_MCP_SYNC": "1"}
    url_file = Path(os.environ["OUT"]) / f"server-{os.environ['LABEL']}.log"
    with url_file.open("w+") as log, subprocess.Popen(
        [opencode, "serve", "--hostname", "127.0.0.1", "--port", "0"],
        env=env,
        stdout=log,
    ) as server:
        try:
            base = None

            def call(method, path, payload=None):
                request = urllib.request.Request(
                    base + path,
                    method=method,
                    data=json.dumps(payload).encode() if payload is not None else None,
                    headers={"Authorization": f"Basic {token}", "Content-Type": "application/json"},
                )
                with urllib.request.urlopen(request, timeout=30) as response:
                    return json.load(response) if response.status != 204 else None

            def ready():
                nonlocal base
                if server.poll() is not None:
                    raise RuntimeError(f"OpenCode exited; see {url_file}")
                log.seek(0)
                for line in log:
                    if line.startswith("server listening on "):
                        base = line.removeprefix("server listening on ").strip()
                        break
                if not base:
                    return False
                try:
                    return bool(call("GET", "/api/info"))
                except urllib.error.HTTPError as error:
                    if error.code != 503:
                        raise
                    return False
                except urllib.error.URLError:
                    return False

            eventually(ready, "OpenCode API did not become ready")
            session = call("POST", "/api/session", {"title": "Aide lifecycle probe"})["data"]["id"]
            route = f"/api/session/{session}"
            wait_route = f"/api/experimental/session/{session}/wait"
            call("POST", route + "/prompt", {"text": "Hello from the first session."})
            call("POST", wait_route)

            def set_rule(value):
                subprocess.run([aide, "decision", "set", "probe-rule", value,
                                "--rationale=exercise context refresh"], check=True)

            set_rule("PROBE-INITIAL-RULE")
            other = call("POST", "/api/session", {"title": "Other Aide probe session"})["data"]["id"]
            call("POST", f"/api/session/{other}/prompt", {"text": "Please debug this failing build."})
            call("POST", f"/api/experimental/session/{other}/wait")
            set_rule("PROBE-UPDATED-RULE")
            follow_up = "PROBE-FOLLOW-UP continue"
            call("POST", f"/api/session/{other}/prompt", {"text": follow_up})
            call("POST", f"/api/experimental/session/{other}/wait")
            repeat = "PROBE-REPEAT debug this again"
            call("POST", f"/api/session/{other}/prompt", {"text": repeat})
            call("POST", f"/api/experimental/session/{other}/wait")
            marker = "PROBE-CONTINUE the first session"
            call("POST", route + "/synthetic", {"text": marker})
            call("POST", wait_route)

            requests = Path(os.environ["OUT"]) / f"requests-{os.environ['LABEL']}.jsonl"

            def model_requests():
                return [json.loads(line)["body"]["messages"] for line in requests.read_text().splitlines()]

            matched = [
                messages for messages in model_requests()
                if any("Please debug this failing build." in str(m.get("content"))
                       for m in messages if m["role"] == "user")
            ]
            assert matched and any(follow_up in str(m) for m in matched), "skill history lost"
            assert any(repeat in str(m) and "earlier AIDE skill instructions" in str(m)
                       for m in matched), "repeated skill did not reuse prior instructions"
            system = [m for m in matched[0] if m["role"] == "system"]
            assert "PROBE-INITIAL-RULE" not in str(system), "live decision leaked into system"
            assert "PROBE-INITIAL-RULE" in str(matched[0]), "initial decision missing"
            follow_up_messages = [m for m in matched[-1] if follow_up in str(m.get("content"))]
            assert "PROBE-UPDATED-RULE" in str(follow_up_messages), "changed decision missing"
            assert "PROBE-INITIAL-RULE" not in str(follow_up_messages), "stale decision repeated"
            for messages in matched:
                assert [m for m in messages if m["role"] == "system"] == system, "system prefix changed"
                assert sum(str(m.get("content")).count("<aide-skills>")
                           for m in messages if m["role"] == "user") == 1
                assert all("<aide-skills>" not in str(m.get("content"))
                           for m in messages if m["role"] == "system")

            continuation = [
                messages for messages in model_requests()
                if any(marker in str(message.get("content")) for message in messages)
            ]
            assert continuation, "the first session did not resume"
            assert all(
                "### debug" not in str(message.get("content"))
                for messages in continuation for message in messages if message["role"] in ("system", "user")
            ), "the first session inherited the second session's matched skill"

            attachment = project / "probe-attachment.txt"
            attachment.write_text("Aide lifecycle probe attachment\n")
            command_text = "Check how the command preserves attachments."
            call("POST", route + "/command", {
                "name": "aide:debug",
                "text": command_text,
                "files": [{"uri": attachment.as_uri()}],
            })
            call("POST", wait_route)
            command_messages = [
                str(message["content"]) for messages in model_requests() for message in messages
                if message["role"] == "user" and command_text in str(message.get("content"))
            ]
            assert command_messages and all(
                content.count("<aide-instructions>") == 1 and "### debug" in content
                for content in command_messages
            ), "the model must receive the requested skill once per command message"
            config_path = Path(os.environ["XDG_CONFIG_HOME"]) / "opencode" / "opencode.json"
            mcp = json.loads(config_path.read_text())["mcp"]
            assert mcp["timeout"] == {"catalog": 10000}, "MCP sync lost native defaults"
            assert mcp["servers"]["aide"]["command"] == [aide, "mcp"], "MCP sync removed Aide"
            assert mcp["servers"]["disabled-probe"]["disabled"], "MCP sync enabled a disabled server"
            assert "imported-probe" in mcp["servers"], "MCP sync did not merge the other assistant's server"

            shell_results = [
                str(message.get("content")) for messages in model_requests() for message in messages
                if message["role"] == "tool" and "OPENCODE_SESSION_ID=" in str(message.get("content"))
            ]
            assert any(f"AIDE_SESSION_ID= OPENCODE_SESSION_ID={session}" in result
                       for result in shell_results), "V2 model shell did not report its host session ID"
            call("POST", route + "/shell", {
                "command": "test -z \"$AIDE_SESSION_ID$OPENCODE_SESSION_ID\" && echo ok > probe-interactive-shell.txt",
            })
            eventually(lambda: (project / "probe-interactive-shell.txt").exists(),
                       "V2 interactive shell received an unrelated Aide session ID")

            db = Path(os.environ["XDG_DATA_HOME"]) / "opencode" / "opencode.db"
            with sqlite3.connect(f"{db.as_uri()}?mode=ro", uri=True) as conn:
                prompt = conn.execute(
                    "SELECT data FROM session_message WHERE session_id = ? AND type = 'user' ORDER BY seq DESC LIMIT 1",
                    (session,),
                ).fetchone()
                assert prompt and "<aide-instructions>" not in prompt[0], "skill instructions leaked into the saved prompt"
                saved = json.loads(prompt[0])
                assert saved["text"] == command_text, "skill command changed the original prompt"
                assert any(f["source"]["uri"] == attachment.as_uri() for f in saved["files"]), (
                    "skill command lost its attachment"
                )

                subprocess.run([aide, "state", "set", "mode", "swarm"], check=True)
                nested = project / "nested"
                nested.mkdir()
                new_session = call("POST", "/api/session", {
                    "title": "Second Aide location",
                    "location": {"directory": str(nested)},
                })["data"]["id"]
                call("POST", f"/api/session/{new_session}/prompt", {"text": "Hello from a nested location."})
                call("POST", f"/api/experimental/session/{new_session}/wait")
                assert "swarm" in subprocess.check_output([aide, "state", "get", "mode"], text=True), (
                    "the second location cleared the active project mode"
                )
                call("POST", route + "/compact", {})
                call("POST", wait_route)
                compacted = conn.execute(
                    "SELECT 1 FROM session_message WHERE session_id = ? AND type = 'compaction' "
                    "AND json_extract(data, '$.status') = 'completed'",
                    (session,),
                ).fetchone()
                assert compacted, "compaction did not persist a completed checkpoint"
                resumed = [
                    messages for messages in model_requests()
                    if any("<conversation-checkpoint>" in str(m.get("content"))
                           for m in messages if m["role"] == "user")
                ]
                assert resumed, "the model did not resume from its checkpoint"
                assert all(
                    sum(str(m.get("content")).count("PROBE-UPDATED-RULE")
                        for m in messages if m["role"] == "user") == 1
                    for messages in resumed
                ), "the first model step after compaction must include the current rule exactly once"

            def state(key, agent=None):
                args = [aide, "state", "get", key]
                if agent:
                    args.append(f"--agent={agent}")
                return subprocess.check_output(args, text=True)

            assert "swarm" in state("mode"), "compaction cleared the active project mode"
            assert "running" in state("status", session), "session was never registered"
            call("DELETE", route)
            eventually(lambda: "No state found" in state("status", session),
                       "deleted session left its Aide state behind")

            trace = project / ".aide" / "_logs" / "debug.log"
            log_text = trace.read_text()
            assert f'setup: location={{"directory":"{nested}"' in log_text, "second location did not load Aide"
            assert "hook session.compaction" in log_text and "event session.compaction.ended" in log_text
            print("  ok    V2 native MCP sync, shell identity, command attachments, location startup, compaction and deletion")
        finally:
            server.terminate()


if __name__ == "__main__":
    main(*sys.argv[1:])
