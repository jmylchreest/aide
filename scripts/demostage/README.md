# DemoStage

DemoStage records a YAML scenario as an MP4, WebVTT captions and a JSON timeline. Named panes keep their state when the layout changes. Use a terminal, a Chromium page or a slide on its own, or arrange them together.

This package lives in the AIDE repository. You can copy the directory elsewhere and use it independently. A plain scenario starts in an empty temporary directory. Only the optional `project` source and examples that call Git need Git.

## Run a demo

On Linux, install Node 22+, Bun, FFmpeg with libx264 and the system libraries required by Chromium. Terminal panes also require Bash, Kitty with kitten, Xvfb with xvfb-run, xauth, woff2_decompress and ImageMagick import.

```sh
cd scripts/demostage
bun install --frozen-lockfile
./node_modules/.bin/playwright-core install chromium
bun run record examples/workshop.yaml --validate
bun run record examples/workshop.yaml
```

Set `CHROME` to use an installed Chromium executable. Each completed run goes into a new `renders/take-*/` directory. Pass `--out /path/to/renders` to change the parent. Only run trusted scenarios. Terminal input, data commands and pages run with your operating system permissions. Temporary homes, displays and workspaces separate state but do not sandbox code. Treat captured text as untrusted when interpolating commands. Review the video and captions before sharing.

| Example                                            | What it demonstrates                                                                                                                                                          |
| -------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [Print workshop](examples/workshop.yaml)           | A Git-free terminal and browser workflow with parallel actions, captured values and themed slides.                                                                            |
| [AIDE project tour](examples/aide-tour.yaml)       | Replays the original three-scene tour, including the two data charts and transitions. Requires Git.                                                                           |
| [Hello AIDE](examples/aide-new-project.yaml)       | A shorter, model-free adaptation of Demo 1. Requires Git and the AIDE CLI on PATH.                                                                                            |
| [First retry](examples/aide-existing-project.yaml) | A shorter, model-free adaptation of Demo 2. Uses the local v0.2.5 tag, Go 1.27.5 or newer and GNU sed. The small fix illustrates the first-delay bound in a disposable clone. |

## Ask Codex about Loom

[The chat example](examples/loom-chat.yaml) opens with Maya telling Codex how she likes reviews. If there’s no matching personal record yet, she clarifies that the preference applies across her projects. In a new chat she asks the same question as Sam. Each has a disposable home and a separate copy of the same project rules and team guide. Only Maya states a personal preference. The final chapter reads it back in a shell so a script can reuse it.

Follow the [live setup](../hello-aide/README.md) and install jq. Live mode uses your signed-in Codex account and consumes model usage. The two profiles separate local state. Both use the same login. Use `--take` with the printed capture directory to edit the film without making new requests.

```sh
bun run record examples/loom-chat.yaml --live
aide memory --layer=personal list --format=json | jq -r '.[].content'
```

To try unpublished skills, set `AIDE_DEMO_SKILLS` to an absolute path containing trusted skill directories. The Loom chat producer copies them into each disposable project's `.aide/skills`. Leave it unset to use the release defaults.

The CLI line prints personal memories. The producer rejects a personal decision here. Maya described a preference without making a rule. The demo starts with an empty personal store. Edit `variables` to change the questions and the example rules. The [producer](../hello-aide/loom-chat.cjs) checks the record type and scope, the fresh conversation and the CLI output before publishing. Review both replies for accuracy. For a walkthrough without model usage, run [the CLI example](examples/loom.yaml).

## Check what carries over

The live scripts describe project facts and choices before checking what the assistant stored. A skill match only means AIDE supplied guidance. An acknowledgement alone cannot tell you whether the preference was saved. Check the personal store, start a fresh chat, and compare the replies.

Use `node ../hello-aide/opencode.cjs --check-context` with the OpenCode prerequisites to test the timeout question in a fresh fixture. It verifies the hook and both timings, and reports how many decision lookups the assistant chose. The separate `--check` integration test explicitly requests both lookups to exercise the tool.

## Record the full AIDE demos

[Build a Rust service](examples/live-new.yaml) follows seven chapters from an empty workspace through a live Codex session, independent Rust and HTTP checks and a handoff to OpenCode in another clone. [Fix a retry bug](examples/live-existing.yaml) follows five chapters of a Codex investigation, including a failing regression test, a fresh session and the passing test.

Follow the [live setup](../hello-aide/README.md) in the sibling directory first. Both examples require Git and signed-in Codex. The Rust example also requires OpenCode and its provider. Live runs consume model usage. Set `AIDE_RELEASE` to an absolute release directory to pin the tools. The [existing project config](../hello-aide/demos/existing-project/config.json) pins the checkout separately to v0.2.5 so the bug is still present. The ordinary `--repository` and `--ref` options apply to a DemoStage workspace, separately from this producer.

```sh
bun run record examples/live-existing.yaml --validate
bun run record examples/live-existing.yaml --live
bun run record examples/live-existing.yaml --live --director guided --director-model gpt-6-luna
bun run record examples/live-new.yaml --live
```

Demo 2 distinguishes two behaviours in v0.2.5. A busy server can trigger several retries with no progress message. The shared HTTP client also has a separate bug when the maximum delay is lower than the starting delay. The regression test uses 100 ms to exercise that case. AIDE’s standard grammar downloader uses a 10 second maximum and a 500 ms starting delay.

For a separate demonstration of the normal retries, copy [the local server test](../hello-aide/demos/existing-project/testdata/busy_test.go) into the disposable v0.2.5 checkout under `aide/pkg/grammar/`. From its `aide` directory run `go test -count=1 -v -run '^TestBusyGrammarServer$' ./pkg/grammar`. The release downloader receives three HTTP 503 responses before the server returns the test payload. The waits vary because the client applies jitter. The live producer runs the delay regression independently.

The live command prints a private take directory. Pass that path to `--take` for subsequent edits. For example, after changing the checklist, rerender with `bun run record examples/live-new.yaml --take renders/live/demo-1-XXXXXX/capture` using the actual path. The take contains terminal and browser pixels, timing and supporting reports. Review it as sensitive material. Incomplete takes cannot be rendered.

The YAML selects the producer, chapter order, labels, intro slide and transitions. The [Rust prompts](../hello-aide/demos/new-project/scenario.cjs), [implementation checks](../hello-aide/demos/new-project/implementation.cjs), [OpenCode handoff](../hello-aide/handoff.cjs) and [Go investigation](../hello-aide/demos/existing-project/scenario.cjs) are shared with the original recorder. DemoStage renders the individual frames, including the original per-turn captions. The `aide` brand uses the repository’s fonts and animated wordmark. Generic demos run without these assets.

A custom `capture.command` runs from the YAML directory with inherited permissions and environment. Only `--live` starts it. It receives `--capture DIRECTORY` and writes [pane images and a timeline](../hello-aide/capture.cjs). Each line in `events.jsonl` is a shot with `view`, `takeaway` and `frames`, or a closing chapter marker with `chapter` and `title`. A frame contains seconds, a left image ID and an optional right image ID. Each ID names a 64-character lowercase hexadecimal PNG stem in `images/`. The right pane retains its last image. Use an `aside` slide before the first reveal. After all checks pass, write `complete.json` containing the capture name and ordered `chapters` pairs of ID and title.

## Give viewers time to read

Set two independent defaults under `pacing`. A number is a fixed hold in seconds, `off` removes the hold, and a WPM rule estimates a duration. The examples cap prompts at three seconds and most results at six. These are editing choices for technical demos.

```yaml
pacing:
  prompt: { wpm: 210, min: 1, max: 3 }
  output: { wpm: 210, min: 2, max: 6 }
  revealDelay: 1
```

Override either setting for one scene or one prompt. Each level inherits omitted settings. A new WPM rule replaces the whole rule for that phase. Its default limits are zero and six seconds. A fixed duration ignores the automatic limits. The output hold starts once the latest panes are visible. An optional `revealDelay` shows a completed terminal response first when the right pane would otherwise update simultaneously. Set it to zero for simultaneous changes. It never exceeds the output hold and is disabled when output timing is off.

In a captured chapter, `turns` uses one-based positions within that chapter, including test runs and handoffs. The JSON timeline lists each turn, view, word counts when available, and holds in seconds. Check the order after a fresh model session because a conditional follow-up can change it.

```yaml
- title: Check what the tests miss
  chapter: 03-reproduce
  layout: [[developer, screen]]
  turns:
    1: { prompt: 3, output: { wpm: 190, min: 3, max: 6 } }
    2: { prompt: off, output: 4 }
  steps: []
```

For interactive scenes use `pacing` on a step. A terminal `run` supports both phases. For a split interaction put prompt timing on `paste` or `type` and output timing on the step that shows the reply. An explicit `seconds` overrides the final step duration. Parallel groups have one settled output. Use sequential steps if the prompt must be visible before submission.

```yaml
steps:
  - pane: shell
    run: echo ready
    pacing: { prompt: off, output: 1 }
  - pane: shell
    run: echo All six checks passed
    pacing: { prompt: 2, output: { wpm: 180, max: 4 } }
```

- Automatic prompt timing counts words and credits the time spent typing. A live producer supplies `reading: { start, submitted, words, answer }` per shot. Frame indices are zero-based. Typing begins at `start` and finishes just before `submitted`. The optional `answer` marks the first settled response. Earlier takes without these markers support output timing only.
- Automatic output timing requires local Tesseract with English data (`tesseract --list-langs` should include `eng`). It compares the latest pane images against the prior view, sums words on changed lines and ignores intermediate frames, scrollback and unchanged panes. OCR is approximate, especially with code. Recognised text stays in memory. Fixed and off modes skip OCR.
- A disabled hold leaves one frame so the action is still visible. Typing, scrolling and transitions retain their own durations. Omit pacing altogether for the original capture timings. A final scene `hold` adds time separately.
- Use `- { pause: 2 }` to freeze the previous frame for two seconds or `- { read: "All six checks passed" }` for a pause based on a specific line. The line controls timing only. This uses the output WPM rule if configured, otherwise 180 WPM with a 1.5 to 6 second range. Use `waitFor` to synchronise with a running application.

## Compare two recordings

Run `node src/compare.cjs ../hello-aide/hello-aide-preview/demo-2/hello-aide.mp4 renders/take-XXXXXX` with your new render directory. Open its `compare.html` locally and select a chapter to start both videos at their respective chapter boundaries. Playback stays at normal speed. Keep the files in place because the page links to both movies. The original needs the matching chapter MP4 files alongside it. To compare two DemoStage renders, supply the older `movie.mp4` instead. The viewer uses both JSON timelines to find shared chapters.

## Put notes beside a video

Run `bun run record examples/video-checklist.yaml` for a [six-second example](examples/video-checklist.yaml). It crops the original terminal out of the published video and pairs it with a checklist.

```yaml
panes:
  clip:
    { type: video, src: walkthrough.mp4, start: 3, duration: 8, frame: false }
  notes: { type: static, slide: checks }
slides:
  checks:
    components:
      - type: checklist
        items:
          - { text: Locate the code, done: true }
          - { text: Reproduce the bug }
scenes:
  - title: Review
    layout: [[clip, notes]]
    columns: [2, 1]
    steps: []
```

Static panes start each scene with their named slide and omit the frame and title bar by default. Use a step such as `{ pane: notes, show: answer, transition: fade, seconds: 3 }` to reveal an answer after a terminal check succeeds. The slide can use values captured earlier in the scene. Use `frame: true` and a `label` for a framed version. Mix static panes with interactive panes, or use one local video with static companions. Video paths resolve beside the YAML file. Set an optional `crop` with pixel values for `x`, `y`, `width` and `height`. Video scenes last for the decoded clip and omit audio. Use short clips because decoded PNGs occupy temporary disk space.

## Reveal progress as a chapter finishes

A captured scene can display an `aside` before its first dashboard frame and a `recap` after the last result. Reuse a slide across chapters. By default, `after` reveals the row when the named chapter finishes. Use this for milestones the producer checks or a take you have reviewed.

```yaml
slides:
  progress:
    components:
      - { type: title, text: How far have we got? }
      - type: checklist
        items:
          - { text: Reproduce the delay, after: 03-reproduce }
          - { text: Verify the fix, after: 05-verify }
```

Add `recap: { slide: progress, seconds: 3 }` to both captured scenes. Add `aside: progress` to the first to start with empty boxes. A newly completed item gets a marker stroke using the accent colour. The animation fits within the hold. Previously completed checks keep their shape. For a fixed state use `done` instead of `after`.

For a question panel use `type: questions` and give each item `question`, `answer` and `after`. See [the Loom example](examples/loom-chat.yaml). Unplaced components in AIDE slides form a centred group. Explicit boxes still determine placement. The branded header keeps the chapter title and progress counter on one line. Captions remain in the subtitle track.

### Wait for recorded evidence

Add an `evidence` rule to a checklist item or question. Give the named chapter a recap of the same slide. In guided mode each rule reads only the chapter named by `after`. Missing evidence leaves the row open. Set `retryLater: true` inside `evidence` to try again on later recaps of the same slide. Use this only when those chapters continue the same task. A test with a custom timeout, for example, cannot explain the delay a user saw with default settings.

```yaml
- type: checklist
  items:
    - text: Verify the fix
      after: 05-verify
      evidence:
        goal: The regression test passes after the fix.
        rightIncludes: "PASS: TestClient_FirstRetryRespectsMaxDelay"
- type: questions
  items:
    - question: Which time zone applies?
      answer: Use UTC for exports.
      after: 02-fresh
      evidence:
        goal: Identify the project's export time zone from the review.
        anchor: UTC
```

Set `director` as in [the replay checklist](examples/memory-replay.yaml). A capture with no `command` is replay-only. It needs a saved take with matching name and chapter IDs. The checklist example uses the two-chapter memory short, separate from the full new-project take.

```sh
bun run record examples/memory-replay.yaml --take renders/sources/08 --director shadow
bun run record examples/memory-replay.yaml --take renders/sources/08 --director guided
bun run record examples/loom-chat.yaml --live --director guided
```

Director evaluates the finished capture before rendering, so model latency adds no screen time. It uses Tesseract on the last left frame of each turn, filtering lines visible at prompt submission when available. `rightIncludes` also sends the last recorded right pane of each turn and requires that literal result there. Use a specific test name. `anchor` requires a term in the supporting quote and any generated answer. Matching ignores case and whitespace differences.

Guided mode checks a short quote against the redacted OCR text. A match allows an animated tick or a new short answer. A grounded answer over 100 characters gets one shortening attempt. Missing evidence, invalid output and provider failures leave the row open. Without Director the authored answer and timing still apply. Shadow mode records proposed reveals without changing the slides. A shadow replay writes reports only.

Review `reveals.json` beside the movie or shadow report for chapter, component and row indices (zero-based), status, source turn (one-based), pane, elapsed model time and any proposed answer. Quotes and full OCR text are omitted. OCR and model judgments can be wrong. A matching phrase alone cannot verify every claim. Keep producer checks for outcomes such as a passing test. Redaction is best effort. Use only captures suitable for your configured provider.

## Place a component

Save this as `card.yaml` in this directory and run `bun run record card.yaml`. A slide-only recording needs neither Git nor a terminal.

```yaml
# yaml-language-server: $schema=./demo.schema.json
version: 1
name: Opening card
theme:
  surface: "#112235"
  highlight: "#a6efcf"
  font: system-ui
  radius: 24
panes: { card: slide }
slides:
  opening:
    components:
      - type: title
        text: Studio report
        eyebrow: Summer edition
        box: { x: 6, y: 10, width: 55, height: 80 }
      - type: metric
        label: Prints
        value: 42
        background: "#25455a"
        align: center
        box: { x: 64, y: 20, width: 30, height: 60 }
scenes:
  - title: Overview
    layout: [[card]]
    steps: [{ pane: card, show: opening }]
    hold: 4
```

Boxes use percentages of the slide pane, measured from the top left. Unplaced components flow vertically. Components support `color`, `background`, `size` in pixels and `align`. A slide's `theme` overrides the global theme. Use quoted six-digit hex colours. The stage and slides accept `background`, `surface`, `text`, `muted`, `accent`, `highlight`, `border`, `font`, `mono`, `gap` and `radius`. Native web pages and terminal content retain their own styling.

| Component      | Content                                                                                                               |
| -------------- | --------------------------------------------------------------------------------------------------------------------- |
| `title`        | `text`, optional `eyebrow` and `subtitle`                                                                             |
| `text`, `code` | `text`, including multiline YAML strings                                                                              |
| `metric`       | `label` and `value`                                                                                                   |
| `list`         | `items` as an array of strings                                                                                        |
| `bars`         | `title`, optional `note`, `limit` and `values`. Supply a mapping such as `{ Tea: 12, Coffee: 20 }` or a dataset name. |

## Direct the recording

Use the [schema](demo.schema.json) for editor completion. `--validate` checks the document and pane references without running actions or opening the repository. Captures, page selectors and command results are verified at runtime.

- Use `layout: [[a]]` for one pane, `[[a,b]]` for two columns, `[[a],[b]]` for two rows or `[[a,b],[c,d]]` for a grid. Rows split evenly by default. Use `columns: [2, 1]` to give the first pane twice the width of the second in every row. Reuse names to keep sessions open.
- A scene has a title, optional caption, layout, steps and optional final `hold` in seconds. Choose `transition: cut`, `fade`, `slide` or `swap`. A swap fades the outgoing pane as it lifts, leaving the other panes in place. The scene controls the first frame. A later step can transition its own pane.
- Set `output: { width: 1920, height: 1080, fps: 12 }` to customise the defaults. Use even dimensions. Step `seconds` sets the screen time after an action, normally 0.5 seconds. `hold` defaults to 2 seconds. Durations round to frames. Real waits for applications do not add to playback time.
- Terminal actions include `run` for a single Bash command with exit checking, `type` for animated input, `paste` for literal input, `key` for a Kitty key and `waitFor` for visible text. Sequential `run`, `type` and ordinary browser text fields show one character at a time with small variations in speed and a little more time at spaces and punctuation. The same text gets the same rhythm on each take. Set `typing: 0.1` for a fixed 100 ms per character. All timings round to at least one frame. Passwords and specialised inputs such as dates fill in one go. For an interactive program, send its name with `paste`, then `key: enter`. Use `timeout` in seconds for command completion or waits, normally 30.
- Browser actions include `goto` for an HTTP(S) URL or workspace file, `click` and `waitFor` for Playwright selectors, `fill: [selector, value]`, `press: [selector, key]` and `scroll` for a signed pixel distance. Slides support `show`, `waitFor` and `scroll`.
- `expect` checks visible text. `capture: { pattern: 'Order (\d+)', as: order }` saves the first regex group or the entire match. Use `selector` within a browser or slide capture to narrow the text. Terminal checks read the visible screen, including the echoed command. Checks and captures add no frames.
- Define initial values in `variables`. Reference them with `"{{order}}"` in later actions, slide text or subsequent scene captions. Titles and captions resolve when a scene starts. Slide content resolves on `show`. Use `when: { variable: order, equals: "42" }` on an action for conditional execution.
- A `parallel` array performs actions on distinct panes and captures one settled frame. Put `seconds` on the group and capture results in subsequent steps.

## Supply content

`files` writes named text files into the temporary workspace without overwriting existing files. `data` entries execute once before filming. Each takes `command` as a program and argument array. The default `text` format creates a variable. Use `json` for a chart mapping or `paths` for a NUL-delimited path list. A paths dataset named `files` exposes `filesCount` and supports `groupBy: directory` or `groupBy: extension` on bar charts.

An optional `project` takes a local repository path relative to the YAML file or a public HTTPS URL. A shallow clone uses `ref` (default `main`) and optionally verifies a pinned `commit`. The CLI resolves `--repository` relative to the current directory and defaults to main. A CLI override clears the configured pin. The exact commit appears in the output metadata and the `revision` and `shortRevision` variables.

```sh
bun run record examples/aide-tour.yaml --repository /path/to/repo --ref main
```

## Development

Run `bun run test` and `bun run check`. Update `src/schema.cjs` and run `bun run schema` to regenerate the editor schema. The checkout test exercises a local Git fixture. No tests require network access.

## Writing a scenario

Start with what someone needs right now. Give them room to ask a follow-up. “Can you help me get familiar with this project?” can come before “My grammar download seems stuck.” Save the tool name or exact command for when the first answer leaves a gap. Keep real constraints in the conversation when the assistant needs them to make a decision.

Use a short chapter title and one sentence that helps the viewer understand what to watch for. Keep success criteria in the checks. When a session comes up short, show what happened and ask for what is still missing.

## Experiment with Director

The default script works without a model. Its retry checks already ask for evidence when recall is incomplete. Director can choose a more specific follow-up from a YAML checkpoint. It cannot write commands, change checks or mark a run successful.

The Rust example uses a fresh Codex CLI call at each checkpoint. Sign in to Codex first. The `--director-model` flag overrides the model for this run only. It has no effect on the assistant you are recording.

```sh
bun run record examples/live-new.yaml --live
bun run record examples/live-new.yaml --live --director guided --director-model gpt-6-luna
bun run record examples/live-new.yaml --take renders/live/demo-1-XXXXXX/capture --director shadow --director-model gpt-6.2-sol
```

Try one checkpoint with plain text on stdin. This prints the choice, elapsed milliseconds and any proposed follow-up as JSON without recording a video or sending the follow-up.

```sh
printf '%s\n' 'The policy is missing from this chat.' | node src/decide.cjs examples/live-new.yaml recall --model gpt-6-luna
```

Each Codex call uses `codex exec --ephemeral` with low reasoning effort, a temporary working directory and a read-only sandbox. It skips user configuration, disables hooks, memories, plugins, apps and shell tools, and constrains the reply with `--output-schema`. The CLI uses your existing authentication and consumes model usage. A new process takes time to start. Allow a longer timeout than you would for a warm local server.

Use an existing capture directory for replay. Shadow replay reads final left-pane images with Tesseract, skips the clone and test runner, and writes `renders/shadow-*/report.json`. OCR can miss text. Replay never starts the producer. Live shadow logs suggestions to `capture/director.jsonl` without sending them. Guided mode can ask once per matched turn. Live producers receive `DEMOSTAGE_DIRECTOR` as JSON containing mode and config and must implement the hook. See `directTurn` in [director.cjs](src/director.cjs) and its [AIDE adapter](../hello-aide/create-demo.cjs).

```yaml
director:
  provider: codex
  model: gpt-6-luna
  # To use Gemma instead, replace the two lines above with these three.
  # provider: local
  # model: gemma
  # endpoint: http://127.0.0.1:19374/v1/chat/completions
  timeoutMs: 15000
  checkpoints:
    recall:
      view: injections
      startsWith: What did we decide about retries
      chapter: 02-design
      turn: 6
      goal: Does the reply explain both the policy and its reason?
      prompts:
        lookup: Please check the project record and cite the decision.
```

The first matching view and prompt prefix wins. Older captures without prompts use view, chapter and one-based turn. Only shadow mode evaluates the optional `default` goal and prompts. Guided mode skips unmatched turns without calling the model. A timeout, invalid response or `abstain` leaves the script in control. The timeout covers one call, including process startup. Remove `default` to check only named turns.

### Let Director skip a repeated question

In [the Rust scenario](examples/live-new.yaml), the first code review has `optionalNext: review-notes`. The [producer](../hello-aide/demos/new-project/implementation.cjs) checks the returned `handled` field before asking its usual second review question. The checkpoint gives the model two ways to ask about gaps and explains when to use each.

- If the review already covers the project decisions, `continue` skips that optional question.
- If the review leaves a gap, Director sends one of the authored questions in its place.
- If Director abstains, fails, times out or runs in shadow mode, the producer asks its usual question.

The fresh-chat checkpoint also requires the producer to find the name Kestrel in a complete first answer. If the assistant only explains the retry policy, the script still asks for the name.

An ordinary checkpoint without `optionalNext` can add a follow-up. It never marks a scripted turn as handled. The producer must explicitly recognise the same name. Keep required actions and checks outside this branch. Compare `handled`, `choice` and `sent` in the live log to see what happened.

### Choose a Director provider

Keep `checkpoints` in place and replace the provider fields in the example above. Only run trusted configurations. Each call includes the goal, recovery prompts and up to 2,600 characters of terminal text with best-effort redaction. Review the content before allowing a command or remote service to process it. An ephemeral CLI session still sends requests to the model provider.

**Local server** is the default when `provider` is absent. Start an OpenAI-compatible Chat Completions server separately, for example llama.cpp’s `llama-server` with `--alias director --port 19374 --reasoning off --reasoning-budget 0`. The local request allows 30 output tokens for the JSON choice. A model that spends them on reasoning can leave the answer empty. The endpoint must use loopback HTTP. The model name must match the server.

```yaml
provider: local
model: director
timeoutMs: 1500
endpoint: http://127.0.0.1:19374/v1/chat/completions
```

**Command** runs a program directly with the configured arguments. It inherits the recorder’s environment and runs in the producer’s working directory for live calls or the invoking directory for replay. Use an absolute script path for both. It receives one JSON document on stdin with `instructions`, `terminal`, `goal`, `recovery`, `choices` and the optional `model`. Exit successfully and print only a JSON object such as `{"choice":"lookup"}` on stdout. Extra fields, unknown actions, non-zero exits and excess output cause abstention. Command output is never executed.

```yaml
provider: command
command: [node, /absolute/path/to/choose.cjs]
model: my-model
timeoutMs: 5000
```

**OpenAI-compatible HTTPS** supports structured JSON responses through Chat Completions (`api: chat`, the default) or Responses (`api: responses`). Supply the complete URL and the name of an environment variable containing the bearer token. Omit `apiKeyEnv` for an unauthenticated gateway. Keep keys out of scenario files. Redirects, embedded credentials and URL query strings are rejected. This connection has separate authentication and billing from the Codex CLI.

```yaml
provider: openai
api: responses
endpoint: https://api.openai.com/v1/responses
apiKeyEnv: OPENAI_API_KEY
model: your-model-id
timeoutMs: 15000
```

## Publish chapters

Run `node src/chapters.cjs renders/take-XXXXXX` after rendering. FFmpeg embeds English captions and chapter titles in `chapters-*/part-N.mp4`. FFprobe checks the result. The master stays untouched. The optional second argument sets the duration limit in seconds (default 480). Longer recordings split between scenes. Shorten any single scene that cannot fit.

## Check coordination

With the AIDE CLI on PATH, run `bun run record examples/loom.yaml` or `bun run record examples/swarm-check.yaml`. The [Loom example](examples/loom.yaml) shows how a personal preference affects one reviewer while both see the same project decision and team guidance. It builds the summary from their actual terminal output. Both examples use disposable profiles. Both require Git. Swarm also uses jq. Its concurrent shell workers exercise coordination and merges. Assistant scheduling, autonomous problem solving and conflict resolution require a separate harness test. Run `AIDE_RELEASE=/path/to/bin bun run test` to include both CLI checks. The directory should contain the aide executable.

## Record a feature story

Run these examples from this directory with `bun run record examples/<name>.yaml`.

- [The missing order](examples/loom-midnight.yaml) uses the Loom chat setup above and Python 3. Two reviewers investigate the same order in separate checkouts. The producer checks the scope of the preference and verifies the fix with offsets on both sides of UTC.
- [Two workers](examples/swarm-replay.yaml) replays saved board states, messages and test output from two concurrent Codex sessions. The four panes show where the workers agreed on an interface and how the merged result was tested. Running this example replays the evidence without starting new workers.
- [A fresh checkout](examples/doctor.yaml) requires Git and an AIDE development build with the project link check. The 0.2.5 release predates that check.

For a short clip, keep the original capture intact. Copy the selected shot events and their images into a separate take, add a chapter marker after each group, and match the scene IDs in the YAML and `complete.json`. Render with `--take` and publish chapters as above. Only use prompts and answers from the same recorded exchange.

## Package boundary

Run `npm pack` to build a local tarball. The CLI, schema and print workshop
are self-contained. The workshop uses the system tools listed above.
The tarball excludes live producers, repository presets, captures and media.
Keep `private: true` until the package is ready for distribution.

Use `theme` for colours, fonts and layout without writing code. In a source
checkout, `branding: name` loads a trusted `brands/name.cjs` preset.
It exports `styles(surface)` for `stage` and `slide`. An optional
`install(page, home, output, background)` prepares the stage. A preset
with `overlay: { x, y }` writes a numbered PNG loop named `logo-%d.png`
into the temporary home. The AIDE preset reads the website fonts and
wordmark from this repository. Generic scenarios omit `branding`.

For the commented Gemma configuration, serve a Gemma model locally with
the alias `gemma` on port 19374 or substitute the model ID and endpoint
your local server advertises. Both examples keep the same checkpoints.

## Recut a short demo

The [short demo catalog](examples/shorts/catalog.yaml) selects turns from
the new or existing project capture by view, prompt prefix and caption.
It uses the source scenario's theme and Director settings. Run the example
below with the path to a new project capture containing `events.jsonl`
and `images/`.

```sh
cut=$(node examples/shorts/prepare.cjs memory path/to/capture renders/cuts)
node src/run.cjs "$cut/film.yaml" --take "$cut" --director guided
```

The editor copies the selected frames into a fresh directory and caps model
waits at five seconds except during the OpenCode handoff. It stops if a
turn is missing, ambiguous or out of order. Review the capture before
adjusting a selector. The captions and evidence rules belong to the edit.
The model can only reveal an item if the recorded evidence supports it.
