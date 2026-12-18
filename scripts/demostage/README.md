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
bun run record examples/live-new.yaml --live
```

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

Start a trusted local chat server supporting structured JSON responses at `http://127.0.0.1:19374/v1/chat/completions` with model alias `director`. Override `director.endpoint` and `director.model` in YAML as needed. Use a warm model and measure latency before filming. A local server could still log or forward data. Only use approved footage. Requests include the goal, recovery prompts and up to 2,600 characters of terminal text with best-effort redaction.

```sh
bun run record examples/live-new.yaml --take renders/live/take-1-paced --director shadow
bun run record examples/live-existing.yaml --live --director shadow
bun run record examples/live-new.yaml --live --director guided
```

Use an existing capture directory for replay. Shadow replay reads final left-pane images with Tesseract, skips the clone and test runner, and writes `renders/shadow-*/report.json`. OCR can miss text. Replay never starts the producer. Live shadow logs suggestions to `capture/director.jsonl` without sending them. Guided mode can ask once per matched turn. Live producers receive `DEMOSTAGE_DIRECTOR` as JSON containing mode and config and must implement the hook. See `directTurn` in [director.cjs](src/director.cjs) and its [AIDE adapter](../hello-aide/create-demo.cjs).

```yaml
director:
  model: director
  timeoutMs: 1500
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

The first matching view and prompt prefix wins. Older captures without prompts use view, chapter and one-based turn. Only shadow mode evaluates the optional `default` goal and prompts. Guided mode skips unmatched turns without calling the model. A timeout, invalid response, `abstain` or `continue` leaves the script in control. The live AIDE examples allow 1.5 seconds per decision. Remove `default` to check only named turns.

## Publish chapters

Run `node src/chapters.cjs renders/take-XXXXXX` after rendering. FFmpeg embeds English captions and chapter titles in `chapters-*/part-N.mp4`. FFprobe checks the result. The master stays untouched. The optional second argument sets the duration limit in seconds (default 480). Longer recordings split between scenes. Shorten any single scene that cannot fit.

## Check coordination

With the AIDE CLI on PATH, run `bun run record examples/loom.yaml` or `bun run record examples/swarm-check.yaml`. The [Loom example](examples/loom.yaml) shows how a personal preference affects one reviewer while both see the same project decision and team guidance. It builds the summary from their actual terminal output. Both examples use disposable profiles. Both require Git. Swarm also uses jq. Its concurrent shell workers exercise coordination and merges. Assistant scheduling, autonomous problem solving and conflict resolution require a separate harness test. Run `AIDE_RELEASE=/path/to/bin bun run test` to include both CLI checks. The directory should contain the aide executable.
