"""Offline Linux amd64 probes. A discovered hook still needs user trust."""
import base64
import hashlib
import json
import os
from pathlib import Path
import runpy
import shlex
import shutil
import subprocess
import sys
import tarfile
import tomllib
import tempfile

from codex import check_overlay, lifecycle

ROOT = Path("/candidate")
TOOLS = runpy.run_path(str(ROOT / "test-plugin-upgrade.py"))
MCP, Registry = TOOLS["MCP"], TOOLS["Registry"]


def read(path):
    return json.loads(path.read_text())


def run(*args, **kw):
    return TOOLS["run"](list(args), **kw)


def probe_mcp(command, project, env, version):
    client = MCP(command, project, env, project / "mcp.log")
    try:
        info = client.initialize().info()
        if info["version"]["version"] != version or Path(info["project_root"]) != project:
            raise RuntimeError(info)
        print("MCP", info["version"]["version"], info["executable"], flush=True)
    finally:
        client.close()


def claude(home, env, version):
    # The two catalogs deliberately use different plugin roots.
    catalog = home / "catalog"
    shutil.copytree(ROOT / "market/.claude-plugin", catalog / ".claude-plugin")
    shutil.copytree(ROOT / "market/claude", catalog / "claude")
    run("claude", "plugin", "validate", "--strict", str(catalog / ".claude-plugin/marketplace.json"), env=env)
    def plugin(*args):
        return run("claude", "plugin", *args, env=env, cwd=home)
    plugin("marketplace", "add", str(catalog))
    plugin("install", "aide@aide")
    [entry] = [p for p in json.loads(plugin("list", "--json")) if p["id"] == "aide@aide"]
    if entry["version"] != version or not entry["enabled"]:
        raise RuntimeError(entry)
    path = Path(entry["installPath"])
    # Pre-provision the previously verified candidate for an offline restart.
    data = home / "data"
    cached = data / "bin" / version / "linux-amd64"
    cached.mkdir(parents=True)
    shutil.copytree(ROOT / "node_modules", data / "dependencies" / version / "node_modules")
    (data / "dependencies" / version / ".ready").touch()
    shutil.copy2(ROOT / "aide", cached / "aide")
    env.update(CLAUDE_PLUGIN_ROOT=str(path), CLAUDE_PLUGIN_DATA=str(data))
    manifest = read(path / ".claude-plugin/plugin.json")
    cmd = manifest["mcpServers"]["aide"]
    probe_mcp([cmd["command"], *[a.replace("${CLAUDE_PLUGIN_ROOT}", str(path)) for a in cmd["args"]]], home, env, version)
    hook = next(h["command"] for h in manifest["hooks"]["UserPromptSubmit"][0]["hooks"] if "skill-injector" in h["command"])
    invoke_hook(shlex.split(hook.replace("${CLAUDE_PLUGIN_ROOT}", str(path))), home, env)
    plugin("uninstall", "aide@aide")


def invoke_hook(command, home, env):
    payload = dict(session_id="native-host-probe", cwd=str(home), prompt="hello", hook_event_name="UserPromptSubmit")
    out = run(*command, input=json.dumps(payload), cwd=home, env=env)
    if not isinstance(json.loads(out), dict):
        raise RuntimeError(out)


def codex(home, env, version):
    (home / ".codex").mkdir()
    def plugin(*args):
        return run("codex", "plugin", *args, cwd=home, env=env)
    plugin("marketplace", "add", str(ROOT / "market"))
    entry = json.loads(plugin("add", "aide@aide", "--json"))
    if entry["version"] != version:
        raise RuntimeError(entry)
    root = Path(entry["installedPath"])
    listing = json.loads(plugin("list", "--json"))
    [enabled] = [p for p in listing["installed"] if p["name"] == "aide" and p["enabled"]]
    expected_root = home / ".codex/plugins/cache" / enabled["marketplaceName"] / "aide" / enabled["version"]
    if (root != expected_root or not (expected_root / "hooks/hooks.json").exists()):
        raise RuntimeError("Codex installer would miss the active hook bundle")
    server = MCP(["codex", "app-server"], home, env, home / "server.log")
    try:
        server.call("initialize", {"clientInfo": {"name": "aide-check", "version": "1.0.0"},
                                   "capabilities": {"experimentalApi": True}})
        server.send({"jsonrpc":"2.0","method":"initialized"})
        [report] = server.call("hooks/list", {"cwds":[str(home)]})["data"]
        hooks = report["hooks"]
        expected = [h for groups in read(root/"hooks/hooks.json")["hooks"].values()
                    for group in groups for h in group["hooks"]]
        if (report["errors"] or len(hooks) < 15 or any(h["source"] != "plugin" for h in hooks)
                or sorted(h["command"] for h in hooks) != sorted(h["command"] for h in expected)):
            raise RuntimeError(report)
        [start] = [h for h in hooks if h["command"].endswith(" hook session-start")]
        if start["additionalContextLimit"] != 8000:
            raise RuntimeError(start)
        print("Codex discovered", len(hooks), "handlers before review:", start["trustStatus"], flush=True)
    finally:
        server.close()
    cmd = read(root/".codex-plugin/plugin.json")["mcpServers"]["aide"]
    probe_mcp([cmd["command"], *cmd["args"]], home, env, version)
    # A non-executable workspace command caused the original exit 126. Run
    # the real registration from a project with the same package and version.
    shadow = home / "node_modules/@jmylchreest/aide-plugin"
    shadow.mkdir(parents=True)
    (shadow / "package.json").write_text(json.dumps({
        "name":"@jmylchreest/aide-plugin", "version":version, "bin":{"aide-plugin":"index.ts"}}))
    (shadow / "index.ts").write_text("process.exit(126)")
    (home / "node_modules/.bin").mkdir()
    (home / "node_modules/.bin/aide-plugin").symlink_to(shadow / "index.ts")
    [prompt] = [h for h in hooks if h["command"].endswith(" hook skill-injector")]
    invoke_hook(shlex.split(prompt["command"]), home, dict(env,PLUGIN_ROOT=str(root)))
    lifecycle(MCP, run, ["codex"], home, env, hooks)
    installer = [cmd["command"], *cmd["args"][:-1], "install", "--platform", "codex"]
    check_overlay(home, env, installer)
    run(*installer, cwd=home, env=env)
    if (home / ".codex/hooks.json").exists():
        raise RuntimeError("Installer duplicated the native Codex hooks")
    plugin("remove","aide@aide")
    if any(p["name"] == "aide" for p in json.loads(plugin("list","--json"))["installed"]):
        raise RuntimeError("Codex plugin still installed")


    # Older marketplaces supplied MCP alone. Recreate the original mixed
    # registration in a separate home, with a partial set of loose handlers.
    legacy = home / "legacy"
    conf = legacy / ".codex"
    conf.mkdir(parents=True)
    catalog = legacy / "catalog"
    shutil.copytree(ROOT / "market/.agents", catalog / ".agents")
    shutil.copytree(ROOT / "market/codex", catalog / "codex", ignore=shutil.ignore_patterns("hooks"))
    old_env = dict(env, HOME=str(legacy), CODEX_HOME=str(conf), AIDE_PROJECT_ROOT=str(legacy))
    run("codex", "plugin", "marketplace", "add", str(catalog), cwd=legacy, env=old_env)
    run("codex", "plugin", "add", "aide@aide", "--json", cwd=legacy, env=old_env)
    with (conf / "config.toml").open("a") as config:
        config.write('\n[mcp_servers.aide]\ncommand="bunx"\nargs=["-y","@jmylchreest/aide-plugin","mcp"]\n')
    commands = {
        "SessionStart":["session-start"], "UserPromptSubmit":["skill-injector"],
        "PreToolUse":["tool-tracker", "write-guard", "pre-tool-enforcer", "context-guard"],
        "PostToolUse":["comment-checker","context-pruning"],
        "Stop":["persistence","session-summary","agent-cleanup","session-end"],
        "SubagentStart":["subagent-tracker"], "PreCompact":["pre-compact"],
        "PostCompact":["post-compact"], "PostToolUseFailure":["tool-observe"],
    }
    loose = {event: [{"matcher":"*", "hooks":[{"type":"command","command":
        "bunx -y @jmylchreest/aide-plugin hook " + name} for name in names]}] for event, names in commands.items()}
    (conf / "hooks.json").write_text(json.dumps({"hooks":loose}))
    run(cmd["command"], *cmd["args"][:-1], "install", "--platform", "codex", cwd=legacy, env=old_env)
    if "aide" in tomllib.loads((conf / "config.toml").read_text()).get("mcp_servers", {}):
        raise RuntimeError("Redundant MCP owner survived migration")
    server = MCP(["codex","app-server"], legacy, old_env, legacy / "server.log")
    try:
        server.call("initialize", {"clientInfo":{"name":"aide-upgrade","version":"1.0.0"},
                                   "capabilities":{"experimentalApi":True}})
        server.send({"jsonrpc":"2.0","method":"initialized"})
        [result] = server.call("hooks/list", {"cwds":[str(legacy)]})["data"]
        if result["errors"] or sorted(h["command"] for h in result["hooks"]) != sorted(h["command"] for h in expected):
            raise RuntimeError(result)
        [start] = [h for h in result["hooks"] if h["command"].endswith(" hook session-start")]
        if start["additionalContextLimit"] != 8000:
            raise RuntimeError(start)
        print("Codex migrated", len(result["hooks"]), "pinned handlers, one MCP provider", flush=True)
    finally:
        server.close()


def development(host, home, env, version):
    if host.startswith("v"):
        cli = shutil.which("opencode-" + host)
        subprocess.run([sys.executable, ROOT / "host-tests/opencode.py", "--stage", "--cli", cli,
                        "--host", host, "--root", ROOT], check=True, timeout=120)
        return
    profile = home / "dev profile"
    project = profile / "project"
    run("bun", ROOT / "scripts/dev-toggle.ts", "dev", "--platform", host, "--profile",
        profile, "--skip-build", env=env, cwd=ROOT)
    if read(profile / "build.json")["sha256"] != hashlib.sha256((ROOT / "aide").read_bytes()).hexdigest():
        raise RuntimeError("Development build identity mismatch")
    launcher = ["bun", profile / (host + ".mjs")]
    if host == "antigravity":
        [plugin] = json.loads(run(*launcher, "plugin", "list", "--json", env=env))
        if not plugin["enabled"] or plugin["name"] != "aide" or not plugin["skills"]:
            raise RuntimeError(plugin)
        root = Path(plugin["path"])
        command = read(root / "mcp_config.json")["mcpServers"]["aide"]
        if command["command"] != str(ROOT / "bin/aide"):
            raise RuntimeError(command)
        probe_mcp([command["command"], *command["args"]], project, dict(env, HOME=str(profile),
                  AIDE_PROJECT_ROOT=str(project)), version)
        return
    if host == "claude":
        details = run(*launcher, "plugin", "details", "aide", env=env)
        if "aide@inline" not in details:
            raise RuntimeError(details)
        root = profile / "market/claude"
    else:
        server = MCP([*launcher, "app-server"], project, env, home / "dev.log")
        try:
            server.call("initialize", {"clientInfo":{"name":"aide-dev","version":"1.0.0"},
                                       "capabilities":{"experimentalApi":True}})
            server.send({"jsonrpc":"2.0","method":"initialized"})
            [report] = server.call("hooks/list", {"cwds":[str(project)]})["data"]
            root = profile / "package"
            if report["errors"] or len(report["hooks"]) != 19 or any(
                    str(root) not in h["command"] for h in report["hooks"]):
                raise RuntimeError(report)
        finally:
            server.close()
        lifecycle(MCP, run, launcher, profile, env, report["hooks"])
    probe_mcp([str(root / "bin/aide"), "mcp"], project,
              dict(env, HOME=str(profile), AIDE_PROJECT_ROOT=str(project)), version)


def main(work):
    pkg = work / "package"
    with tarfile.open(ROOT / "plugin.tgz") as tar:
        for item in tar:
            if not item.isfile() or not item.name.startswith("package/") or ".." in Path(item.name).parts:
                raise ValueError("Unexpected package entry: " + item.name)
            path = work / item.name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(tar.extractfile(item).read())
            if item.mode & 0o111:
                path.chmod(0o755)
    manifest = read(pkg / "package.json")
    version = manifest["version"]
    if not run(ROOT / "aide", "version").startswith("aide version " + version + " "):
        raise RuntimeError("Binary must be built with the candidate package version " + version)
    shutil.copy2(ROOT / "aide", pkg / "bin/aide")
    shutil.copytree(ROOT / "node_modules", work / "node_modules")
    registry = Registry(work)
    try:
        registry.latest = version
        binary = read(ROOT / "binary/package.json")
        if manifest["optionalDependencies"][binary["name"]] != version or binary["version"] != version:
            raise RuntimeError("Candidate binary package pin mismatch")
        if (ROOT / "binary.tgz").exists():
            path = work / "binary.tgz"
            shutil.copyfile(ROOT / "binary.tgz", path)
            digest = base64.b64encode(hashlib.sha512(path.read_bytes()).digest()).decode()
            registry.packages[binary["name"]] = {version: dict(binary, dist={
                "tarball": registry.url + "/tarballs/binary.tgz", "integrity":"sha512-" + digest})}
        else:
            registry.add(binary, [(ROOT / "aide", "bin/aide")])
        for dep in manifest["dependencies"]:
            registry.dependency(dep, ROOT)
        archive = work / "plugin.tgz"
        shutil.copyfile(ROOT / "plugin.tgz", archive)
        digest = base64.b64encode(hashlib.sha512(archive.read_bytes()).digest()).decode()
        registry.packages[manifest["name"]] = {version: dict(manifest, dist={
            "tarball": registry.url + "/tarballs/plugin.tgz", "integrity":"sha512-" + digest})}
        for host in ["claude", "codex", "v1", "v2", "antigravity"]:
            if sys.argv[1] not in ("all",host):
                continue
            print("Testing", host, version, flush=True)
            home = work / host
            (home / ".aide").mkdir(parents=True)
            env = dict(os.environ, HOME=str(home), CODEX_HOME=str(home/".codex"),
                       CLAUDE_CONFIG_DIR=str(home/".claude"), AIDE_PROJECT_ROOT=str(home),
                       BUN_CONFIG_REGISTRY=registry.url, BUN_INSTALL_CACHE_DIR=str(home/"bun-cache"))
            if host in ("claude","codex"):
                (claude if host == "claude" else codex)(home, env, version)
            else:
                oc = host.startswith("v")
                script = "opencode.py" if oc else "antigravity.py"
                cli = shutil.which("opencode-" + host if oc else "agy")
                root = pkg if oc else ROOT / "market/antigravity"
                subprocess.run([sys.executable, ROOT/"host-tests"/script,"--cli",cli,"--root",root,
                                *(["--host",host] if oc else [])],check=True,timeout=120)
            print("PASS release", host, flush=True)
            development(host, home, env, version)
            print("PASS dev", host, flush=True)
    finally:
        registry.close()


with tempfile.TemporaryDirectory(dir=Path.home()) as scratch:
    main(Path(scratch))
