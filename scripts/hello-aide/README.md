# AIDE recordings

## Record a different project

The [project tour](demos/project-tour) uses two Kitty terminals and two Chromium pages. It reads Git history and tracked paths without running the project's build or calling a model. It starts with a single pane, adds a second pane and ends with a 2×2 grid.

From `scripts/hello-aide`, install the Node dependency and Chromium as described in [One-time setup](#one-time-setup). The tour needs Linux, Git, Bash, Node 22+, FFmpeg with libx264, Kitty with kitten, Xvfb with xvfb-run, xauth, woff2_decompress and ImageMagick import. It runs without an AIDE release or model credentials.

```sh
npm run record -- demos/project-tour --validate
npm run record -- demos/project-tour
npm run record -- demos/project-tour --repository /path/to/project --ref main
npm run record -- demos/project-tour --repository https://github.com/jmylchreest/aide.git --ref v0.2.5
```

Each run creates a fresh ignored `renders/take-*/` folder with `movie.mp4`, `movie.vtt` and `recording.json`. The JSON records the exact revision and scene timings. The recorder uses a disposable shallow clone. Uncommitted files stay out of the recording.

### Write a scenario

Copy `demos/project-tour` to a new folder. [config.json](demos/project-tour/config.json) selects the repository and names each pane. [scenario.cjs](demos/project-tour/scenario.cjs) exports ordered scenes. [checks.cjs](demos/project-tour/checks.cjs) exports named assertions. The optional [views.cjs](demos/project-tour/views.cjs) shows how to script custom browser content from live Git data.

```json
{
  "project": { "repository": "/path/to/project", "ref": "main" },
  "panes": { "shell": "terminal", "site": "browser" }
}
```

Config paths resolve from the demo directory. Command-line paths resolve from your current directory. A new `--repository` defaults to its `main` branch. Pass `--ref` for another branch, release tag, full Git ref or commit. An optional `project.commit` pins the expected full SHA. Either command-line override clears that pin for the run.

For a project containing an `index.html`, try this `scenario.cjs`.

```js
module.exports = [
  {
    title: "Inspect the checkout",
    layout: [["shell"]],
    steps: [{ pane: "shell", run: "git status --short --branch" }],
  },
  {
    title: "Open the homepage",
    caption: "Check the page title against the source.",
    layout: [["shell", "site"]],
    transition: "fade",
    steps: [
      { pane: "site", goto: "index.html" },
      { pane: "site", waitFor: "h1", seconds: 1 },
      { check: "heading" },
    ],
    hold: 3,
  },
];
```

The corresponding `checks.cjs` can read the project directory, isolated process environment, selected source and live panes. Throw an error or return false to stop before publishing a take.

```js
const assert = require("node:assert/strict");
module.exports = {
  async heading({ panes }) {
    assert.ok((await panes.site.page.locator("h1").first().innerText()).trim());
  },
};
```

Rows share height and each row divides its width equally among its named panes. Use `[["a"], ["b"]]` for a vertical split or `[["a", "b"], ["c", "d"]]` for four panes. Reusing a name preserves shell or page state, even across hidden scenes. Each scene accepts `cut` (default), `fade` or `slide`. The first frame uses the scene transition. On subsequent actions, add `transition` to animate just that pane, for example `{ pane: "site", scroll: 400, transition: "fade" }`. Steps run in order. The recorder captures after each action and holds the result for `seconds` (default 0.5), then holds the last frame for `hold` (default 2). Timing rounds to 12 fps.

| Pane     | Actions                                                                                                                                                                                                          |
| -------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Terminal | `run` types a single Bash command and checks its exit status. Use `type` and `key` for interactive prompts. `waitFor` matches visible text.                                                                      |
| Browser  | `goto` opens an HTTP(S) URL or checkout file. `click` and `waitFor` use Playwright selectors. `fill` and `press` take a pair such as `["input", "Enter"]`. `scroll` moves by a signed number of pixels.          |
| Either   | `script` takes an async function receiving `{ pane, project, env, source, snapshot }`. Use `pane.page` for Playwright or `pane.text()` for the terminal. Call `await snapshot(seconds)` for intermediate frames. |

Only run trusted demo files. Even validation loads JavaScript modules. Temporary directories and displays keep state separate, but scripts and terminal commands run with your operating system permissions. Review recordings for private content before sharing.

The original `create-demo` and `create-demo-2` commands retain their specialised live Codex and AIDE workflows. The retry walkthrough requires the AIDE source and its Go package. Use `record` for unrelated repositories.

## Check the recorder

Run `npm test` with Node 22 or later and Git. The tests use temporary folders and simulated services. They do not need model accounts or touch the preview library.

After setup, run `npm run scripted` for a model-free recording with the Rust fixture. Check `hello-aide-preview/rehearsal/` for six chapters, captions and the full video.

## Record Demo 1

From this directory, run the following command after the one-time setup.

```sh
npm run create-demo
```

Open [the recording library](http://127.0.0.1:8794/) or start it with `npm run preview`. Each command replaces only its own successful recording in `hello-aide-preview/`. If a take fails, the previous recording stays available.

| Command                 | Folder       | Contents                                     |
| ----------------------- | ------------ | -------------------------------------------- |
| `npm run create-demo`   | `demo-1/`    | Full seven-chapter walkthrough               |
| `npm run create-demo-2` | `demo-2/`    | Join an existing project and fix a retry bug |
| `npm run check-hooks`   | `hooks/`     | Short live injection check                   |
| `npm run scripted`      | `rehearsal/` | Optional model-free rehearsal                |

Open `hello-aide.mp4` in the relevant folder for the complete video. Its numbered clips and captions support chapter playback.

## Record Demo 2

Run `npm run create-demo-2` from this directory, then [watch the second walkthrough](http://127.0.0.1:8794/demo-2/). The video lives in `hello-aide-preview/demo-2/hello-aide.mp4`. The first recording stays in place.

Use the same terminal, browser and Codex setup as Demo 1 with Go 1.27.5 or newer. This scenario needs neither Rust nor an OpenRouter key.

Choose the source in [demos/existing-project/config.json](demos/existing-project/config.json). The recorded commit already respects configured limits. We propose a shorter default for the first wait and test it in the clone. To follow the local main branch, keep `repository`, set `ref` to `main` and remove `commit`. You can also set `ref` to a local release tag such as `v0.2.5` or a full 40-character commit ID. The optional `commit` field checks that the chosen ref resolves to the expected commit.

The recorder reads local Git history without fetching from GitHub or changing your checkout. It records the resolved revision in `instance.json` and checks for the bug before the first prompt. A revision that already contains the fix stops the scenario. The running AIDE tools still use the latest stable release unless you set `AIDE_RELEASE`.

The mirror, clone, Go caches and test terminals live in a disposable `/var/tmp/aide-demo-*` directory.

1. Clone the configured AIDE source, survey the project and read the team's existing decisions.
2. Follow a grammar download to the shared retry client and check its callers.
3. Ask Codex to write a regression test before changing the code. Show the failure in another terminal.
4. Record the retry policy and open a fresh Codex conversation with the live Injections view.
5. Fix the implementation in the clone and rerun the Go package tests.

The runner also checks the first retry with an independent Go test overlay before and after the change. It removes the overlay before returning control to Codex. Edit the prompts in [scenario.cjs](demos/existing-project/scenario.cjs) and the retry checks in [checks.cjs](demos/existing-project/checks.cjs). The fix belongs only to the disposable clone.

## One-time setup

Use Linux x86-64 with Node 22+, npm, Bun with bunx, Git, gh, jq, Rust via rustup, util-linux script, FFmpeg with libx264, Kitty and kitten, Xvfb with xvfb-run, xauth, woff2_decompress, ImageMagick import and Python 3 for preview. Sign in to Codex CLI with file-based login. Install OpenCode at /usr/bin/opencode and unlock the openrouter.ai entry in rosec or provide OPENROUTER_API_KEY via your environment. Both models consume account usage.

```sh
npm install --ignore-scripts --no-package-lock
PLAYWRIGHT_SKIP_BROWSER_GC=1 ./node_modules/.bin/playwright-core install chromium
cargo fetch --locked --manifest-path fixture/Cargo.toml
```

The recorder downloads the latest stable AIDE and aide-web, verifies the release digests and checks the running versions. For a pinned run set AIDE_RELEASE to an absolute folder containing aide, aide-web and a version file without the leading v. Set CHROME to select a browser executable.

## Check both integrations

Run `npm run check-hooks` to film a [short hook check](http://127.0.0.1:8794/hooks/) without replacing the main recording. This uses both model accounts. Codex saves one decision, starts a fresh conversation and answers a question. OpenCode receives the shared decision in a separate clone. Both turns show the live Injections stream. The recorder fails if the event count does not increase or the expected source is missing.

The live recorder installs the released AIDE package into the private Codex home, pins the generated hook commands to the same release and checks them against an allowlist. It asks Codex for the hook hashes and records trust only in the disposable config. This requires the Codex app-server hooks/list API (tested with Codex 0.178.0). OpenCode loads the matching version through its native plugin setting. The MCP server stays pinned to the verified binary in both profiles.

## What Demo 1 shows

1. Start with a fresh Git repository. Inspect the running instance, remember the Rust example and import the Rust and GitHub Actions blueprints. Record the team’s use of Docker in production.
2. Ask Codex to record the agreed behaviour and rationale. Review the combined decision log. The number and names of decisions vary by run.
3. Open with “Let’s build it.” Codex works from the saved design, then indexes the Rust code.
4. Show the static scan results in Findings. If the release supports reporting and resolving reviews, ask Codex to log confirmed gaps, then verify the fixes before closing them. On older releases a clean scan switches to Decisions for the separate code review. Trace a timeout, fix any gaps, run the tests and scan again.
5. Ask for a production-like handoff without naming the runtime. Check for a Dockerfile or Containerfile and a .dockerignore. The demo does not build or publish an image.
6. Exercise the real local service. Verify authentication, response content and recovery after both failures.
7. Export decisions to Git. Clone into a second home and check the imported topics after the OpenCode plugin starts. OpenCode explains the timeout using the shared decisions.

The temporary Codex AGENTS.md covers brevity, verification, attribution and permission to accept findings and the restriction to local Rust builds and tests without deployment or publication. The review skill is available. The live prompts leave symbol discovery and tool selection to the model. Only the model-free rehearsal runs preselected symbol lookups.

The recorder drives real terminals and Chromium, shortens waits and holds completed replies for reading. Codex imports the blueprints, records decisions, implements the service and packaging, assesses findings and fixes the code. The runner checks the results, repeats the offline tests and build, exercises the HTTP endpoint and handles the Git export and clone. Edit the live prompts in create-demo.cjs, demos/new-project/scenario.cjs, demos/new-project/implementation.cjs and handoff.cjs. Review before publishing because model replies vary. For a six-chapter rehearsal without model calls use `npm run scripted`. Only the rehearsal and standalone handoff test use prepared Rust code and decisions. The rehearsal skips the live opening and the OpenCode handoff.

## Isolation and cleanup

Live mode uses your signed-in Codex account and consumes model usage. It links the login file into a temporary Codex profile outside the example repository. The recorder disables Codex memory generation, retrieval and external memory import. It checks both memory feature flags with codex features list before starting. Conversation history is still available within the session. AIDE stores project knowledge separately.

Codex runs with workspace writes enabled and network access for the AIDE daemon socket and loopback tests. Cargo runs offline with a private copy of the public crates.io cache and index. The runner executes the generated Rust tests and binary locally. Use a separate account or VM if you need a security boundary.

The recorder uses a private temporary home, repository, display, browser profile, generated credential file and loopback services. Normal exit, errors, Ctrl+C, SIGHUP and SIGTERM trigger shutdown and removal of the run directory. Completed output, installed dependencies, your login and any externally supplied release remain. A forced kill or power loss can leave the private /tmp/aide-demo-\* directory printed at startup. Never serve that directory.

## Try the teammate handoff in OpenCode

Run this separately from the video recorder. Install OpenCode on the system path (tested with 2.5.0), then unlock the openrouter.ai entry in rosec. The launcher reads the AI Assistant field at startup. An existing OPENROUTER_API_KEY environment variable takes precedence. Keep credentials out of shell history and recordings.

```sh
node opencode.cjs --check
node opencode.cjs
```

The check makes a small paid OpenRouter request using GLM 5.3 Flash and verifies two AIDE tool calls and both timings. The second command opens an interactive session. Try asking “Why does the eighth call time out? What did we agree should happen next?”

Each run builds a disposable Git repository from the finished Rust fixture, the two blueprints and the nine decisions from the scripted rehearsal. The launcher exports decisions, clones into a separate home and lets the OpenCode plugin initialise the AIDE session. It checks every shared topic and the nine project answers. OpenCode uses a standalone server with only the AIDE decision lookup and list tools allowed through MCP. The launcher removes the temporary homes and downloaded release on exit. Your regular OpenCode profile stays untouched.
## Recording the daily report

The Swarm session recording used AIDE commit `1949b5d`. For source builds set `AIDE_SOURCE` to the absolute path of that trusted, built checkout and `AIDE_RELEASE` to its bin folder (including version). The hooks use the checkout's generated Codex config and skills, and OpenCode loads its local plugin. Without AIDE_SOURCE, standard recordings use the published plugin.

Run `node scripts/hello-aide/swarm-capture.cjs` from the demo branch with CHROME and an existing private OUT directory. This runs the real Codex CLI using your login, two workers and the AIDE Swarm skill. It consumes model usage. The temporary profile approves selected local AIDE tools and uses workspace-write with network access. It never answers shell approval prompts. Stop capture by creating a file named `stop` in the printed temporary home. Inspect the trace for incomplete work and remove that home once you have checked the bundle.

The recorder observes the work. It does not assign tasks, create worker branches, publish integration state or merge changes. The recorder selects the orchestrator session and expands the dashboard after three tasks finish. Verify that all ten tasks share that parent and the integration record names the same session. Confirm both worker tips are ancestors of the target. For orders.csv expect four accepted orders, two rejects, GBP 100 and EUR 45 net.

The reviewed edit uses `scripts/demostage/examples/daily-report.yaml` and `daily-edit.cjs`. Frame numbers, crops and captions are specific to that take. For a new run, inspect trace.jsonl, review the fixture code and run `node scripts/hello-aide/swarm-proof.cjs /var/tmp/aide-demo-XXXXXX` with the printed temporary home and the same OUT. This captures the Git graph and runs the combined Python tests. Check the session screenshots and update the selections and expected commit before rendering. Keep raw material private.

To package this edition run `python3 scripts/hello-aide/edition.py REVIEW PREVIOUS OUTPUT DOCS` with the approved MP4/VTT pairs, extracted prior release, output folder and site docs directory respectively. This updates the manifest and prints the archive digest. Review the captions and chapter names for any changed take before release.
