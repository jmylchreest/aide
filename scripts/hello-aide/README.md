# AIDE recordings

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

Choose the source in [demo-2.json](demo-2.json). The default tag and commit pin the pre-fix version of AIDE so the retry bug is reproducible. To follow the local main branch, replace the whole file with `{"ref":"main"}`. You can also set `ref` to a local release tag such as `v0.2.5` or a full 40-character commit ID. The optional `commit` field checks that the chosen ref resolves to the expected commit.

The recorder reads local Git history without fetching from GitHub or changing your checkout. It records the resolved revision in `instance.json` and checks for the bug before the first prompt. A revision that already contains the fix stops the scenario. The running AIDE tools still use the latest stable release unless you set `AIDE_RELEASE`.

The mirror, clone, Go caches and test terminals live in a disposable `/var/tmp/aide-demo-*` directory.

1. Clone the configured AIDE source, survey the project and read the team's existing decisions.
2. Follow a grammar download to the shared retry client and check its callers.
3. Ask Codex to write a regression test before changing the code. Show the failure in another terminal.
4. Record the retry policy and open a fresh Codex conversation with the live Injections view.
5. Fix the implementation in the clone and rerun the Go package tests.

The runner also checks the first retry with an independent Go test overlay before and after the change. It removes the overlay before returning control to Codex. Edit the prompts in `existing.cjs`. The fix belongs only to the disposable clone.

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

The recorder drives real terminals and Chromium, shortens waits and holds completed replies for reading. Codex imports the blueprints, records decisions, implements the service and packaging, assesses findings and fixes the code. The runner checks the results, repeats the offline tests and build, exercises the HTTP endpoint and handles the Git export and clone. Edit the live prompts in create-demo.cjs, scenario.cjs, implementation.cjs and handoff.cjs. Review before publishing because model replies vary. For a six-chapter rehearsal without model calls use `npm run scripted`. Only the rehearsal and standalone handoff test use prepared Rust code and decisions. The rehearsal skips the live opening and the OpenCode handoff.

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
