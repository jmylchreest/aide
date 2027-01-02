"""Check native plugin discovery in a disposable Antigravity CLI installation."""

import argparse
import json
import os
import runpy
import subprocess
import shlex
import shutil
import tempfile
from pathlib import Path


def check(cli: Path, root: Path, home: Path) -> None:
    env = {
        "HOME": str(home),
        "USERPROFILE": str(home),
        "PATH": os.environ["PATH"],
        "XDG_CONFIG_HOME": str(home / ".config"),
        "XDG_CACHE_HOME": str(home / ".cache"),
        "XDG_DATA_HOME": str(home / ".local/share"),
        "AGY_CLI_DISABLE_AUTO_UPDATE": "1",
    }

    def plugin(*args: str) -> str:
        return subprocess.run(
            [str(cli), "plugin", *args], cwd=home, env=env, text=True,
            stdout=subprocess.PIPE, check=True, timeout=60,
        ).stdout

    manifest = json.loads((root / ".antigravity-plugin/plugin.json").read_text())
    skills = sorted(p.parent.name for p in (root / "skills").glob("*/SKILL.md"))
    if json.loads(plugin("list", "--json")):
        raise RuntimeError("Expected a clean Antigravity profile")
    plugin("validate", "--strict", str(root))
    plugin("install", str(root))
    [installed] = json.loads(plugin("list", "--json"))
    expected = {
        "name": "aide",
        "version": manifest["version"],
        "enabled": True,
        "mcpServers": ["aide"],
        "hooks": ["aide"],
    }
    if any(installed.get(k) != v for k, v in expected.items()):
        raise RuntimeError(f"Unexpected plugin registration: {installed}")
    if not skills or sorted(installed["skills"]) != skills:
        raise RuntimeError(f"Unexpected skills: {installed['skills']}")
    dest = Path(installed["path"]).resolve()
    if dest != (home / ".gemini/config/plugins/aide").resolve():
        raise RuntimeError(f"Install outside disposable profile: {dest}")
    for name in ["hooks.json", "mcp_config.json", "bin/aide-wrapper.ts", "src/cli/index.ts"]:
        if (dest / name).read_bytes() != (root / name).read_bytes():
            raise RuntimeError(f"Plugin file mismatch: {name}")
    # Pre-provision the exact binary and locked runtime modules for an offline
    # run. Native hook processes can get only a plugin cwd and no PLUGIN_DATA.
    candidate = Path(__file__).resolve().parents[1]
    binary = candidate / "aide"
    if not binary.is_file():
        candidate = candidate.parent
        binary = candidate / "bin/aide"
    version = manifest["version"]
    data = home / ".gemini/antigravity-cli/plugin_data/aide"
    deps = data / "dependencies" / version
    cache = data / "bin" / version / "linux-amd64"
    deps.mkdir(parents=True)
    cache.mkdir(parents=True)
    (deps / ".ready").touch()
    (deps / "node_modules").symlink_to(candidate / "node_modules", target_is_directory=True)
    shutil.copy2(binary, cache / "aide")
    work = home / "work"
    (work / ".aide").mkdir(parents=True)
    hooks = json.loads((dest / "hooks.json").read_text())["aide"]
    hook_env = dict(env, ANTIGRAVITY_CLI="1", AIDE_MCP_SYNC="0", AIDE_PROJECT_ROOT=str(work),
                    BUN_CONFIG_REGISTRY="http://127.0.0.1:1")
    tools = Path(__file__).resolve().parent.parent / "test-plugin-upgrade.py"
    mcp = runpy.run_path(str(tools))["MCP"]
    server = json.loads((dest / "mcp_config.json").read_text())["mcpServers"]["aide"]
    command = [server["command"], *[arg.replace("${PLUGIN_ROOT}", str(dest)) for arg in server["args"]]]
    client = mcp(command, work, dict(hook_env, PLUGIN_ROOT=str(dest), PLUGIN_DATA=str(data)), home / "mcp.log")
    try:
        info = client.initialize().info()
        if info["version"]["version"] != version or Path(info["project_root"]) != work:
            raise RuntimeError(info)
    finally:
        client.close()
    for event in ("SessionStart", "PreInvocation"):
        payload = dict(conversationId="native-agy-probe", hookEventName=event, workspacePaths=[str(work)],
                       artifactDirectoryPath=str(work), lastUserInput="hello", invocationNum=0)
        result = subprocess.run(shlex.split(hooks[event][0]["command"]), input=json.dumps(payload),
                                text=True, env=hook_env, cwd=dest, stdout=subprocess.PIPE,
                                check=True, timeout=hooks[event][0]["timeout"])
        response = json.loads(result.stdout)
        if not isinstance(response, dict) or (event == "SessionStart" and "<aide-context>" not in result.stdout):
            raise RuntimeError(f"{event} did not produce valid AIDE output: {response}")
    if (dest / ".aide").exists() or (dest / "node_modules").exists():
        raise RuntimeError("Native hooks wrote caches inside the installed plugin")
    plugin("disable", "aide")
    [disabled] = json.loads(plugin("list", "--json"))
    if disabled["enabled"]:
        raise RuntimeError("Native plugin stayed enabled")
    plugin("enable", "aide")
    plugin("uninstall", "aide")
    if json.loads(plugin("list", "--json")) or dest.exists():
        raise RuntimeError("Antigravity uninstall left a plugin behind")
    print(f"Antigravity verified {manifest['version']}, MCP, hooks and {len(skills)} skills")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--root", type=Path, required=True)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="aide-agy-") as tmp:
        check(args.cli.resolve(), args.root.resolve(), Path(tmp).resolve())
