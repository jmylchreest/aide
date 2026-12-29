"""Exercise each native OpenCode plugin loader against a staged local package."""

import argparse
import base64
import json
import os
from pathlib import Path
import re
import secrets
import signal
import subprocess
import tempfile
import time
from urllib.request import build_opener, ProxyHandler, Request


def v2_skills(cli, cwd, env):
    password = secrets.token_hex(16)
    token = base64.b64encode(f"opencode:{password}".encode()).decode()
    env = {**env, "OPENCODE_PASSWORD": password}
    opener = build_opener(ProxyHandler({}))
    with tempfile.TemporaryFile(mode="w+") as output, subprocess.Popen(
        [*cli, "serve", "--hostname", "127.0.0.1", "--port", "0"],
        cwd=cwd, env=env, stdout=output, stderr=subprocess.STDOUT, start_new_session=True,
    ) as server:
        try:
            skills = []
            deadline = time.monotonic() + 35
            while time.monotonic() < deadline:
                output.seek(0)
                logs = output.read()
                if server.poll() is not None:
                    raise RuntimeError(logs[-1600:])
                match = re.search(r"server listening on (http://127\.0\.0\.1:\d+)", logs)
                if match:
                    request = Request(match[1] + "/api/skill", headers={"Authorization": f"Basic {token}"})
                    with opener.open(request, timeout=10) as response:
                        skills = json.load(response)["data"]
                    # V2 serves built-in skills while the project plugin is still loading.
                    if any(skill.get("id") == "aide-review" for skill in skills):
                        return skills
                time.sleep(0.25)
            ids = [s.get("id") for s in skills]
            raise RuntimeError(f"Timed out waiting for aide-review, received {ids}. {logs[-1400:]}")
        finally:
            # Staged runs include a Bun launcher above the server.
            if server.poll() is None:
                os.killpg(server.pid, signal.SIGTERM)
            try:
                server.wait(5)
            except subprocess.TimeoutExpired:
                os.killpg(server.pid, signal.SIGKILL)
                server.wait(5)
            # The launcher can exit while its child still flushes the profile.
            deadline = time.monotonic() + 3
            while time.monotonic() < deadline:
                try:
                    os.killpg(server.pid, 0)
                except ProcessLookupError:
                    break
                time.sleep(0.05)
            else:
                try:
                    os.killpg(server.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass


def check(host, cli, root, home, stage=False):
    if stage:
        repo = root
        home = home / "isolated profile"
        root = home / "package"
    project = home / "project"
    config = home / ".config/opencode"
    env = {
        "HOME": str(home), "PATH": os.environ["PATH"], "TMPDIR": str(home),
        "XDG_CONFIG_HOME": str(home / ".config"), "XDG_DATA_HOME": str(home / "data"),
        "XDG_CACHE_HOME": str(home / "cache"), "XDG_STATE_HOME": str(home / "state"),
        "AIDE_PROJECT_ROOT": str(project), "AIDE_DEBUG": "1", "AIDE_MCP_SYNC": "0",
        "OPENCODE_DISABLE_DEFAULT_PLUGINS": "1", "OPENCODE_DISABLE_MODELS_FETCH": "1",
        "OPENCODE_DISABLE_AUTOUPDATE": "1", "npm_config_offline": "true",
        "npm_config_registry": "http://127.0.0.1:1", "BUN_CONFIG_REGISTRY": "http://127.0.0.1:1",
    }
    def run(*args):
        return subprocess.run(args, cwd=project, env=env, check=True, timeout=45,
                              text=True, capture_output=True)

    if stage:
        env["PATH"] = str(cli.parent) + os.pathsep + env["PATH"]
        staging = {**env, "HOME": str(home.parent), "TMPDIR": str(home.parent)}
        for key in ("XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME",
                    "AIDE_PROJECT_ROOT"):
            staging.pop(key, None)
        result = subprocess.run(
            ["bun", repo / "scripts/dev-toggle.ts", "dev", "--platform", "opencode",
             "--profile", home, "--skip-build"], cwd=repo, env=staging, timeout=45, text=True,
            capture_output=True)
        if result.returncode:
            raise RuntimeError(result.stderr[-1500:])
        cli = ["bun", home / "opencode.mjs"]
        env["OPENCODE_CONFIG_CONTENT"] = '{"plugins":["-aide"]}'
    else:
        config.mkdir(parents=True)
        (project / ".aide").mkdir(parents=True)
        cli = [cli]

    run("git", "init", "-q")
    run("git", "-c", "user.name=Aide", "-c", "user.email=probe@example.invalid",
        "commit", "--allow-empty", "-qm", "Probe")
    version = run(*cli, "--version").stdout.strip()
    if not re.search(rf"(?:^|\s)v?{host[1]}\.", version):
        raise AssertionError(f"Expected {host}, received {version}")
    settings = ({"plugin": [str(root / "src/opencode/index.ts")]} if host == "v1"
                else {"plugins": [str(root)]})
    binary = root / "bin/aide"
    if stage:
        generated = json.loads((config / "opencode.json").read_text())
        servers = generated["mcp"] if host == "v1" else generated["mcp"]["servers"]
        if servers["aide"]["command"] != [str(binary), "mcp"] or any(
                generated.get(key) != value for key, value in settings.items()):
            raise AssertionError(f"Unexpected staged config: {generated!r}")
    else:
        (config / "opencode.json").write_text(json.dumps(settings))
    if host == "v1":
        result = run(*cli, "--print-logs", "debug", "config")
        paths = json.loads(result.stdout).get("skills", {}).get("paths", [])
        if paths.count(str(root / "skills")) != 1:
            raise AssertionError(f"Expected one registered skill root, found {paths}. {result.stderr[-1000:]}")
        logs = result.stderr
    else:
        skills = v2_skills(cli, project, env)
        if sum(s.get("id") == "aide-review" for s in skills) != 1:
            raise AssertionError(f"Expected aide-review. {str(skills)[:350]}")
        logs = (project / ".aide/_logs/debug.log").read_text()
    selected = re.findall(r"aide hooks init:.*? binary=(.*?) skipInit=", logs)
    if selected != [str(binary)]:
        raise AssertionError(f"Expected {binary} once, saw {selected}")
    print(json.dumps({"host": version, "entry": settings, "binary": selected[0],
                      "version": run(binary, "version").stdout.strip(), "skills": True}))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", choices=["v1", "v2"], required=True)
    parser.add_argument("--cli", required=True, type=Path)
    parser.add_argument("--root", required=True, type=Path)
    parser.add_argument("--stage", action="store_true",
                        help="Use --root as the source checkout and exercise the dev toggle profile")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="oc-") as scratch:
        check(args.host, args.cli.resolve(), args.root.resolve(), Path(scratch), args.stage)
