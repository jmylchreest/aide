# What did that turn cost?

This edit uses a private local report for the recorded Codex and OpenCode orders sessions. The report contains tool arguments and unredacted prompts. Keep it outside version control. The sample USD 1 per million tokens is an illustrative input rate.

Build the dashboard in aide-web/web and install the DemoStage dependencies. Set CHROME to the Chromium executable. From scripts/demostage, put the reviewed report.json in renders/turn-inspector and run

    cd renders/turn-inspector
    node ../../examples/turn-inspector/capture.cjs
    node ../../examples/turn-inspector/edit.cjs
    node ../../src/run.cjs film.yaml --take . --out .
    node ../../src/chapters.cjs take-<new-id>

For a different recording, check the report for private data, verify the measured values, update the edit and its report digest, and review every chapter before publishing. Only the final MP4, WebP poster and VTT belong in the gallery archive.
