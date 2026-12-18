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
  workspace,
  output,
) {
  const displayEnv = {
    HOME: home,
    TMPDIR: home,
    PS1: "$ ",
    PROMPT_COMMAND: 'printf "%s" "$?" > "$HOME/.status"',
    PATH: env.PATH,
    LANG: "C.UTF-8",

    KITTY_LISTEN_ON: "unix:" + home + "/kitty",
    XAUTHORITY: home + "/Xauthority",
  };
  const font = "red-hat-mono-latin-wght-normal";
  const local = join(home, ".local", "share", "fonts");
  mkdirSync(local, { recursive: true });
  require("node:fs").copyFileSync(
    require.resolve(
      "@fontsource-variable/red-hat-mono/files/" + font + ".woff2",
    ),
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
      "-screen 0 " + output.width + "x" + output.height + "x24 -nolisten tcp",
      "bash",
      "-c",
      'echo "$DISPLAY"; echo "$XAUTHORITY"; exec kitty --config NONE --listen-on "$KITTY_LISTEN_ON" "$@"',
      "demo",
      ...[
        "linux_display_server=x11",
        "allow_remote_control=socket-only",
        "remember_window_size=no",
        "initial_window_width=926",
        "initial_window_height=914",
        "background=#1e1c1b",
        "foreground=#fcf4e5",
        "cursor=#ff9058",
        "font_size=13",
        "font_family=Red Hat Mono",
        "window_padding_width=7",
      ].flatMap((v) => ["-o", v]),
      "--directory",
      workspace,
      "-o",
      "shell_integration=disabled",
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
    if (session.exitCode !== null) return;
    // Close the PTY before stopping the private display.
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
  });
  const stream = require("node:readline").createInterface({
    input: session.stdout,
  });
  const lines = stream[Symbol.asyncIterator]();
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
        ...(size ? ["-crop", size.width + "x" + size.height + "+0+0"] : []),
        "-depth",
        "8",
        "png:-",
      ],
      {
        ...opts,
        timeout: 4000,
        maxBuffer: output.width * output.height * 5,
      },
    ).toString("base64");
  await delay(2000);
  return { remote, capture };
};
