// Capture only a new X server. Never fall back to the caller's display.
const { readLine } = require("./process.cjs");
const { spawn, execFileSync } = require("node:child_process");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const assert = require("node:assert/strict");

module.exports = async function display(
  home,
  env,
  children,
  profile,
  workspace,
) {
  const wide = env.AIDE_WIDE_TERMINAL === "1";
  const width = wide ? 1870 : 926;
  const displayEnv = {
    HOME: home,
    ...(env.GOPROXY
      ? { GOPROXY: env.GOPROXY, GOTOOLCHAIN: env.GOTOOLCHAIN }
      : {}),
    TMPDIR: home,
    PS1: "$ ",
    ...(workspace
      ? { PROMPT_COMMAND: 'printf "%s" "$?" > "$HOME/.status"' }
      : {}),
    PATH: env.PATH,
    LANG: "C.UTF-8",
    ...(profile ? { CODEX_HOME: profile } : {}),
    KITTY_LISTEN_ON: "unix:" + home + "/kitty",
    XAUTHORITY: home + "/Xauthority",
  };
  const font = "red-hat-mono-latin-wght-normal";
  const local = join(home, ".local", "share", "fonts");
  mkdirSync(local, { recursive: true });
  require("node:fs").copyFileSync(
    join(__dirname, "../../docs/themes/shared", font + ".woff2"),
    join(local, font + ".woff2"),
  );
  execFileSync("woff2_decompress", [font + ".woff2"], {
    env: displayEnv,
    cwd: local,
  });
  const opts = { env: displayEnv, cwd: home };
  // xvfb-run selects the display and creates the cookie before launching Kitty.
  const session = spawn(
    "xvfb-run",
    [
      "-a",
      "-s",
      workspace
        ? "-screen 0 1920x1080x24 -nolisten tcp"
        : "-screen 0 " + width + "x914x24 -nolisten tcp",
      "bash",
      "-c",
      'echo "$DISPLAY"; echo "$XAUTHORITY"; exec kitty --config NONE --listen-on "$KITTY_LISTEN_ON" "$@"',
      "demo",
      ...[
        "linux_display_server=x11",
        "allow_remote_control=socket-only",
        "remember_window_size=no",
        "initial_window_width=" + width,
        "initial_window_height=914",
        "background=#1e1c1b",
        "foreground=#fcf4e5",
        "cursor=#ff9058",
        "font_size=" + (wide ? 17 : 13),
        "font_family=Red Hat Mono",
        "window_padding_width=7",
      ].flatMap((v) => ["-o", v]),
      ...(workspace
        ? ["--directory", workspace, "-o", "shell_integration=disabled"]
        : []),
      "bash",
      "--noprofile",
      "--norc",
      "-i",
    ],
    { ...opts, stdio: ["ignore", "pipe", "inherit"], detached: true },
  );
  session.on("error", (error) => console.error("Display", error.message));
  const exited = new Promise((resolve) => session.once("close", resolve));
  children.push(async () => {
    try {
      if (session.exitCode !== null) return;
      // Ask Kitty to close its PTY first so Codex can flush its profile before
      // xvfb-run removes the display and its authentication cookie.
      try {
        execFileSync("kitten", ["@", "close-window"], {
          ...opts,
          timeout: 1200,
          stdio: "ignore",
        });
      } catch {
        // The terminal may already be closed.
      }
      if (
        await Promise.race([
          exited.then(() => true),
          delay(3000, false, { ref: false }),
        ])
      )
        return;
      try {
        process.kill(-session.pid, "SIGTERM");
      } catch (error) {
        if (error.code !== "ESRCH") throw error;
      }
      await Promise.race([exited, delay(1500, null, { ref: false })]);
    } finally {
      if (profile) await require("./stop-profile.cjs")(displayEnv);
    }
  });
  const output = require("node:readline").createInterface({
    input: session.stdout,
  });
  const lines = output[Symbol.asyncIterator]();
  displayEnv.DISPLAY = await readLine(lines, "Xvfb display startup");
  displayEnv.XAUTHORITY = await readLine(lines, "Xvfb cookie startup");
  assert(/^:\d+$/.test(displayEnv.DISPLAY));
  // A typed chunk can look like a Kitty flag. Send literal bytes, including
  // leading dashes and backslashes, without parsing them as CLI arguments.
  const remote = (command, ...args) => {
    const typing = command === "send-text";
    return execFileSync(
      "kitten",
      ["@", command, ...(typing ? ["--stdin"] : args)],
      {
        ...opts,
        input: typing ? args[0] : undefined,
        timeout: 4000,
        encoding: "utf8",
      },
    );
  };
  const capture = (size) =>
    execFileSync(
      "import",
      [
        "-window",
        "root",
        ...(workspace && size
          ? ["-crop", size.width + "x" + size.height + "+0+0"]
          : []),
        "-depth",
        "8",
        "png:-",
      ],
      {
        ...opts,
        timeout: 4000,
        maxBuffer: 12e6,
      },
    ).toString("base64");
  // Under concurrent load, Xvfb can be ready before Kitty has opened its socket.
  for (let attempt = 0; attempt < 120; attempt++) {
    if (session.exitCode !== null || session.signalCode) break;
    try {
      const screen = execFileSync("kitten", ["@", "get-text"], {
        ...opts,
        encoding: "utf8",
        stdio: ["ignore", "pipe", "ignore"],
        timeout: 1000,
      });
      if (screen.trim().endsWith("$")) return { remote, capture };
    } catch {
      // Wait for the first prompt without writing input into a partial session.
    }
    await delay(150);
  }
  throw Error("Kitty did not reach a shell prompt");
};
