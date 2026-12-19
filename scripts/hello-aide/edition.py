"""Build a checked, media-only release from the previous archive and approved cuts."""
import hashlib
import json
import re
import shutil
import subprocess
import sys
from pathlib import Path

cues = {
    5: [
        "We want the first retry to wait no more than 100 ms.",
        "The new test fails. The current first wait can reach 500 ms.",
        "Save the proposed limit.",
        "In a fresh chat, Codex gets the limit from AIDE.",
        "Now try the same test.",
        "Codex changes the first wait and runs the package tests.",
        "The tests pass.",
    ],
    6: [
        "How long should Kestrel wait before moving on?",
        "AIDE saves the timeout and the reason for skipping retries.",
        "Try a different assistant.",
        "A teammate clones the project and opens OpenCode.",
        "OpenCode explains the eighth call using the shared project decision.",
        "250 ms, then move on.",
    ],
    7: [
        "A busy server can make the downloader wait between attempts.",
        "Follow the shared client.",
        "The downloader, updater and dashboard share the retry code.",
        "Check the other callers first.",
    ],
    8: [
        "Kestrel is the nickname for our test client.",
        "Start a fresh chat.",
        "Ask about retries without mentioning the client by name.",
        "Codex remembers Kestrel.",
    ],
    10: [
        "Ask Codex for a tour of the project before changing anything.",
        "Now check the team’s notes.",
        "Compare the answer with the project decisions in AIDE Web.",
        "The notes explain the design.",
    ],
    11: [
        "Does authentication run before the server checks the query?",
        "A malformed request gets 400 before authentication. A failed test can leave the service running.",
        "Check both fixes.",
        "The service rejects invalid requests and keeps going after a timeout.",
        "Both findings are resolved.",
    ],
    12: [
        "The team already has a Rust blueprint. Can we use it here?",
        "Check the project notes.",
        "Record how the team plans to build and ship this service.",
        "Then review the code.",
        "Codex checks the implementation and reports two concrete problems.",
        "Both appear in Findings.",
    ],
}
notes = {
    2: "Trace a slow grammar download, propose a 100 ms first retry limit and check the change in a fresh chat.",
    4: "Ask Codex to use AIDE Swarm. Follow two workers from separate worktrees to a tested daily sales report.",
    5: "Can a fresh chat pick up a proposed retry limit and turn a failing test green?",
    7: "Trace the shared HTTP client before changing how long the grammar downloader waits.",
    11: "Watch Codex verify two findings, fix them and run the checks again.",
}

def build(source, previous, target, docs):
    target.mkdir(exist_ok=True)
    manifest = docs / "preview/demos/recordings.json"
    films = json.loads(manifest.read_text())
    assets = []
    for i, film in enumerate(films, 1):
        name = film["id"]
        assert name == f"demo-{i}"
        folder = previous if i in (3, 9, 13) else source
        video = target / (name + ".mp4")
        shutil.copyfile(folder / video.name, video)
        data = json.loads(subprocess.check_output([
            "ffprobe", "-v", "error", "-show_chapters", "-show_format", "-of", "json", video
        ]))
        film["total"] = float(data["format"]["duration"])
        assert 0 < film["total"] < 480
        if i in notes:
            film["note"] = notes[i]
        if i == 4:
            film["title"] = "Two workers, one daily report"
            assert "report" in data["chapters"][-1]["tags"]["title"].lower()
        chapters = []
        for j, chapter in enumerate(data["chapters"]):
            title = chapter["tags"]["title"]
            slug = (re.sub("[^a-z0-9]+", "-", title.lower()).strip("-") if i == 4
                    else film["chapters"][j]["slug"])
            chapters.append(dict(title=title, slug=slug, start=float(chapter["start_time"])))
        assert chapters and len(set(c["slug"] for c in chapters)) == len(chapters)
        film["chapters"] = chapters
        track = video.with_suffix(".vtt")
        text = (folder / track.name).read_text().strip().split("\n\n")
        if i in cues:
            assert len(text) == 1 + len(cues[i])
            for j, cue in enumerate(cues[i], 1):
                text[j] = text[j].splitlines()[0] + "\n" + cue
        track.write_text("\n\n".join(text) + "\n")
        poster = video.with_suffix(".webp")
        if folder == previous:
            shutil.copyfile(previous / poster.name, poster)
        else:
            subprocess.run(["ffmpeg", "-loglevel", "error", "-ss", str(film["total"] * .59),
                            "-i", video, "-frames:v", "1", "-vf", "scale=1280:-2", "-y", poster], check=True)
        assets.extend([video.name, track.name, poster.name])
    manifest.write_text(json.dumps(films, ensure_ascii=False, indent=2) + "\n")
    subprocess.run(["tar", "-cf", "demos.tar", *assets], cwd=target, check=True)
    print(hashlib.sha256((target / "demos.tar").read_bytes()).hexdigest())

if __name__ == "__main__":
    build(*map(Path, sys.argv[1:]))
