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

The full live Codex and OpenCode workflows stay in the sibling `hello-aide` directory. The YAML examples need no model credentials.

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

- Use `layout: [[a]]` for one pane, `[[a,b]]` for two columns, `[[a],[b]]` for two rows or `[[a,b],[c,d]]` for a grid. Each row splits its width equally. Reuse names to keep sessions open.
- A scene has a title, optional caption, layout, steps and optional final `hold` in seconds. Choose `transition: cut`, `fade` or `slide`. The scene controls the first frame. A later step can transition its own pane.
- Set `output: { width: 1920, height: 1080, fps: 12 }` to customise the defaults. Use even dimensions. Step `seconds` sets the screen time after an action, normally 0.5 seconds. `hold` defaults to 2 seconds. Durations round to frames. Real waits for applications do not add to playback time.
- Terminal actions include `run` for a single Bash command with exit checking, `type` for animated input, `paste` for literal input, `key` for a Kitty key and `waitFor` for visible text. Use `typing: 0.1` for 0.1 seconds of video per character. For an interactive program, send its name with `paste`, then `key: enter`. Use `timeout` in seconds for command completion or waits, normally 30.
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
