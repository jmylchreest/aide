import { stageDemos } from "./preview/demos/stage";
import { execFileSync } from "node:child_process";
import {
  cpSync,
  watch,
  existsSync,
  mkdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { relative, dirname } from "node:path/posix";

const read = (path: string) => readFileSync(path, "utf8");
const task = process.argv[2];
const git = (...args: string[]) =>
  execFileSync("git", args, { encoding: "utf8" }).trim();

// The last Docusaurus tag records precisely which older releases were published.
// Keep that boundary, including gaps, without maintaining a second version list.
const cutoff = "0.2.5";
const legacy: string[] = JSON.parse(
  git("show", "refs/tags/v" + cutoff + ":docs/versions.json"),
);
const versions = git("tag", "--list", "v*", "--sort=-version:refname")
  .split("\n")
  .filter((tag) => /^v\d+\.\d+\.\d+$/.test(tag))
  .map((tag) => tag.slice(1));
const boundary = versions.indexOf(cutoff);
if (boundary < 0 || legacy.some((v) => !versions.includes(v)))
  throw Error("Missing manual release tags. Fetch the full tag history.");
versions.splice(boundary, versions.length, ...legacy);

// The published alias always follows the newest stable release.
const editions = ["next", ...versions.toReversed()];
const preview = task === "serve";
const config = Bun.YAML.parse(read("colophon.yaml"));
const site = config.sites[0];
const manual = site.documentation.directory;
if (!/^[a-z][a-z0-9-]*$/.test(manual) || !existsSync(manual))
  throw Error("Expected a local manual directory in colophon.yaml");
const ports = { lens: 8483, console: 8484 };
const theme = process.argv[3] || site.theme;
if (!theme || !Object.hasOwn(ports, theme))
  throw Error("Choose console or lens");
const port = ports[theme as keyof typeof ports];
const root = preview ? ".preview/" + theme : ".site";
const destination = root + "/themes/" + theme;
mkdirSync(root, { recursive: true });
for (const dir of ["themes", "content", manual, "public"])
  rmSync(root + "/" + dir, { recursive: true, force: true });
cpSync("content", root + "/content", { recursive: true });
const previewSources = ["preview/fonts", "preview/tools"];
const sources = ["themes/shared", "themes/" + theme];
if (preview) sources.push(...previewSources);
const font = "../contrib/fonts/woff2/AIDEDotsSquare-Regular.woff2";
function stage(file: string, target: string) {
  const input = readFileSync(file);
  const bytes = file.endsWith(".html")
    ? Buffer.from(
        input
          .toString()
          .replaceAll("LATEST", versions[0])
          .replaceAll("AIDE_THEME", theme)
          .replaceAll("AIDE_PREVIEW", preview ? "data-preview" : ""),
      )
    : input;
  if (existsSync(target) && readFileSync(target).equals(bytes)) return;
  mkdirSync(dirname(target), { recursive: true });
  writeFileSync(target, bytes);
}
const prismFiles = [
  "prism.js",
  "wordmark.js",
  "prism.css",
  "aide-dots.json",
  ...(preview ? ["marks.js", "marks.css"] : []),
];
function stageThemes() {
  for (const source of sources) {
    for (const file of new Bun.Glob("**/*").scanSync({
      cwd: source,
      onlyFiles: true,
    }))
      if (!/^demo-\d+\.(webp|mp4|vtt)$/.test(file))
        stage(source + "/" + file, destination + "/" + file);
  }
  stage(font, destination + "/AIDEDotsSquare-Regular.woff2");
  stage(
    dirname(font) + "/AIDEDotsSoft-Bold.woff2",
    destination + "/AIDEDotsSoft-Bold.woff2",
  );
  if (preview) {
    for (const file of new Bun.Glob("AIDEDots*-Bold.woff2").scanSync(
      dirname(font),
    ))
      stage(dirname(font) + "/" + file, destination + "/" + file);
  }
  for (const file of prismFiles)
    stage("../contrib/fonts/" + file, destination + "/" + file);
}
stageThemes();
const demoAssets = await stageDemos(destination);
site.theme = theme;
site.documentation.versions = editions;
writeFileSync(root + "/colophon.yaml", Bun.YAML.stringify(config, null, 2));
const stagedManual = root + "/" + manual;
mkdirSync(stagedManual);

function page(file: string) {
  return file
    .replace(/\\/g, "/")
    .replace(/^(intro|index)\.md$/, "")
    .replace(/\/index\.md$|\.md$/, "");
}
// Keep the original file path for the first revision so relative Markdown links
// resolve to a logical page across editions. Later revisions share its directory.
const pages = new Map<string, Set<string>>();
const files = new Map<string, string>();
// Cache historical source text so development edits can recalculate the first
// release's delta against "next" without extracting the tags again.
const history = new Map<string, Map<string, string>>();
// Align trailing comments within each example before rendering or indexing.
// Skip quoted hashes, full-line comments and other fenced languages.
function alignExamples(markdown: string) {
  return markdown.replace(
    /^```([^\n]*)\n([\s\S]*?)^```[ \t]*$/gm,
    (block, language, source: string) => {
      if (!["bash", "sh", "text", "toml", ""].includes(language.trim()))
        return block;
      const lines = source.split("\n");
      const parts = lines.map((line) =>
        line.trimStart().startsWith("#")
          ? null
          : line.match(
              /^((?:[^"'#\\]|\\.|"(?:[^"\\]|\\.)*"|'[^']*')+?) +(# .+)$/,
            ),
      );
      const widths = parts.map((part) => (part ? Bun.stringWidth(part[1]) : 0));
      const column = Math.max(...widths) + 2;
      const aligned = lines.map((line, i) => {
        const part = parts[i];
        return part ? part[1] + " ".repeat(column - widths[i]) + part[2] : line;
      });
      return block.replace(source, () => aligned.join("\n"));
    },
  );
}

// Normalise punctuation in published snapshots before Colophon builds the
// manual and its search index. Keep command options and Markdown rules intact.
function legacyProse(markdown: string) {
  return (
    markdown
      .replaceAll("`aide dashboard` (or `aide dash`)", "`aide dashboard`")
      // Per-agent state is independent of the global execution mode.
      .replaceAll(
        "aide state set mode eco --agent=worker-1",
        "aide state set stage review --agent=worker-1",
      )
      .replaceAll(
        "aide state get mode --agent=worker-1",
        "aide state get stage --agent=worker-1",
      )
      // Preserve command separators such as "git diff -- path" in examples.
      .split(/(^```[^\n]*\n[\s\S]*?^```[ \t]*$)/gm)
      .map((part, index) => (index % 2 ? part : normaliseProse(part)))
      .join("")
  );
}

function normaliseProse(markdown: string) {
  return markdown
    .replaceAll("| — |", "| None |")
    .replaceAll("**–20", "**-20")
    .replaceAll("–", " to ")
    .replaceAll("fuzzy matching -- 24", "fuzzy matching across 24")
    .replaceAll("never updated again —", "never updated again,")
    .replaceAll("cannot reach it —", "cannot reach it.")
    .replaceAll(
      "`Server: unreachable — socket present but this shell's sandbox denies connect()`",
      "`Server: unreachable` when the socket exists but the shell sandbox blocks `connect()`",
    )
    .replace(
      /^(- |\d+\. )(\*\*.+?\*\*|\[.+?\]\(.+?\)|`[^`]+`)([^\n]*?) (?:—|--) /gm,
      (_, marker, label, suffix) =>
        marker + label + suffix + "\\\n" + " ".repeat(marker.length),
    )
    .replace(
      / (?:—|--) (see|they|this|it|use|run|aide|the AI|you|prefer|higher|Codex|CI)\b/g,
      (_, word) => ". " + word[0].toUpperCase() + word.slice(1),
    )
    .replaceAll(" — ", ", ")
    .replaceAll(" -- ", ", ");
}
function editionSource(release: string) {
  const cached = history.get(release);
  if (cached) return cached;
  const source = release === "next" ? manual : root + "/tag";
  if (release !== "next") {
    // Read only tracked documentation. Never run scripts from a historical tag.
    rmSync(source, { recursive: true, force: true });
    mkdirSync(source);
    // Tags published before the migration used docs/docs.
    const tag = "refs/tags/v" + release;
    // ls-tree otherwise filters the tag's docs tree by our docs/ working directory.
    const folders = git(
      "ls-tree",
      "--full-tree",
      "-d",
      "--name-only",
      tag + ":docs",
    ).split("\n");
    const directory = folders.includes(manual) ? manual : "docs";
    if (!folders.includes(directory)) throw Error("Missing manual in " + tag);
    const tree = tag + ":docs/" + directory;
    const archive = execFileSync(
      "git",
      ["-C", "..", "archive", "--format=tar", tree],
      { maxBuffer: 64 * 1024 * 1024 },
    );
    execFileSync("tar", ["-xf", "-", "-C", source], { input: archive });
    // Pin corrections to one release so later development edits cannot leak back.
    const errata = "errata/" + release;
    if (existsSync(errata)) cpSync(errata, source, { recursive: true });
  }
  const current = new Map<string, string>();
  for (const path of new Bun.Glob("**/*.md").scanSync({ cwd: source })) {
    const slug = page(path);
    // The sidebar already lists every reference chapter, including newer ones.
    if (slug === "reference") continue;
    if (!files.has(slug)) files.set(slug, path.replaceAll("\\", "/"));
    if (current.has(slug))
      throw Error("Duplicate page " + slug + " in " + release);
    const raw = read(source + "/" + path).replaceAll("\r\n", "\n");
    const body = raw
      .replace(/^---\r?\n[\s\S]*?\n---\r?\n/, "")
      .trim()
      .replace(
        /^:::([a-z]+)\n([\s\S]*?)\n:::/gm,
        (_, kind, text) =>
          "> **" +
          kind[0].toUpperCase() +
          kind.slice(1) +
          "**\n>\n> " +
          text.replaceAll("\n", "\n> "),
      )
      .replace(/\]\(\/docs\/([^#)]*)/g, (_, target) => {
        const file = target.endsWith("/")
          ? target + "index.md"
          : target + ".md";
        return "](" + relative(dirname(path.replaceAll("\\", "/")), file);
      });
    // Some tagged chapters supplied their only title in frontmatter.
    const legacyTitle = raw
      .match(/^---\n([\s\S]*?)\n---\n/)?.[1]
      .match(/^title: (.+)$/m)?.[1];
    const chapter =
      legacyTitle && !/^# /m.test(body)
        ? "# " + legacyTitle + "\n\n" + body
        : body;
    current.set(
      slug,
      alignExamples(release === "next" ? chapter : legacyProse(chapter)),
    );
  }
  if (!current.has("")) throw Error("Missing overview for " + release);
  if (release !== "next") history.set(release, current);
  return current;
}
function stageManual() {
  // Share summaries by chapter so tagged Markdown remains immutable.
  const descriptions: Record<string, string> = JSON.parse(
    read(manual + "/descriptions.json"),
  );
  const staged = new Set<string>();
  let previous = new Map<string, string>();
  for (const release of editions) {
    const current = editionSource(release);
    pages.set(release, new Set(current.keys()));
    // Colophon carries a revision forward until a change or a removal.
    for (const slug of new Set([...current.keys(), ...previous.keys()])) {
      const body = current.get(slug);
      if (body === previous.get(slug)) continue;
      const meta = {
        slug,
        since: release,
        removed: body === undefined,
        order: slug.startsWith("getting-started") ? 1 : slug ? 2 : 0,
      };
      const file = stagedManual + "/" + files.get(slug)!;
      mkdirSync(dirname(file), { recursive: true });
      const target = staged.has(file)
        ? file.replace(/\.md$/, "-" + release + ".md")
        : file;
      if (body !== undefined && !descriptions[slug]?.trim())
        throw Error(
          "Add a summary to descriptions.json for " +
            (slug || "the introduction"),
        );
      const revision =
        "---\ntype: documentation\n" +
        (body === undefined
          ? ""
          : "description: " + JSON.stringify(descriptions[slug]) + "\n") +
        "docs: " +
        JSON.stringify(meta) +
        "\n---\n" +
        (body ?? "") +
        "\n";
      staged.add(target);
      if (!existsSync(target) || read(target) !== revision)
        writeFileSync(target, revision);
    }
    previous = current;
  }
  for (const file of new Bun.Glob("**/*.md").scanSync({
    cwd: stagedManual,
  })) {
    const target = stagedManual + "/" + file;
    if (!staged.has(target)) rmSync(target);
  }
}
try {
  stageManual();
} finally {
  // Each tagged edition is cached in memory for subsequent preview edits.
  rmSync(root + "/tag", { recursive: true, force: true });
}

if (preview) {
  const addr = "127.0.0.1:" + port;
  const server = Bun.spawn(["colophon", "serve", "--addr", addr], {
    cwd: root,
    env: { ...process.env, SITE_URL: "http://" + addr },
    stdout: "inherit",
    stderr: "inherit",
  });
  for (const dir of [...sources, manual, "content"]) {
    let timer: ReturnType<typeof setTimeout>;
    watch(dir, { recursive: true }, () => {
      clearTimeout(timer);
      timer = setTimeout(() => {
        try {
          if (dir === manual) stageManual();
          else if (dir === "content")
            cpSync(dir, root + "/content", { recursive: true });
          else stageThemes();
        } catch (err) {
          console.error(err);
        }
      }, 140);
    });
  }

  watch("../contrib/fonts", (_, file) => {
    if (file && prismFiles.includes(file)) stageThemes();
  });
  for (const signal of ["SIGINT", "SIGTERM"] as const)
    process.on(signal, () => server.kill());
  process.exit(await server.exited);
}

execFileSync("colophon", ["docs", "plan"], {
  cwd: root,
  stdio: ["ignore", "ignore", "inherit"],
});
const result = Bun.spawnSync(["colophon", "build"], {
  cwd: root,
  stdout: "inherit",
  stderr: "inherit",
});
if (result.error) throw result.error;
if (result.exitCode !== 0) process.exit(result.exitCode ?? 1);

// Keep existing Docusaurus bookmarks working, including their section fragments.
const output = root + "/public";
if (!preview) {
  const excluded = ["marks.js", "marks.css"];
  for (const dir of previewSources)
    excluded.push(
      ...new Bun.Glob("**/*").scanSync({ cwd: dir, onlyFiles: true }),
    );
  for (const file of excluded)
    if (existsSync(output + "/" + file))
      throw Error("Preview asset in published output: " + file);
}
for (const file of ["demos/index.html", "recordings.js", "demos.js", "demos.css",
  ...demoAssets,
]) {
  if (!existsSync(output + "/" + file)) throw Error("Missing demo asset " + file);
}
const manifest = JSON.parse(read(output + "/docs/manifest.json"));
if (manifest.latest !== versions[0]) throw Error("Incorrect default manual");
for (const [release, slugs] of pages) {
  const edition = manifest.editions.find(
    (e: { version: string }) => e.version === release,
  );
  if (!edition?.search_manifest)
    throw Error("Missing search index for " + release);
  const published = output + "/docs/v/" + release + "/";
  const articles = JSON.parse(read(published + "manifest.json"));
  if (articles.length !== slugs.size)
    throw Error("Unexpected page count for " + release);
  const aliases =
    release === manifest.latest ? [release + "/", ""] : [release + "/"];
  for (const slug of slugs) {
    const suffix = slug ? slug + "/" : "";
    const file = published + suffix + "index.html";
    if (!existsSync(file)) throw Error("Missing " + file);
    for (const prefix of aliases) {
      if (!prefix && !suffix) continue;
      redirect(output + "/docs/" + prefix + suffix, published + suffix);
    }
  }
  if (slugs.has("reference/architecture")) {
    for (const prefix of [...aliases, "v/" + release + "/"])
      redirect(
        output + "/docs/" + prefix + "reference/",
        published + "reference/architecture/",
      );
  }
}

// Colophon lists every release. Advertise the stable manual in the public
// sitemap while leaving each edition's own links and search index intact.
const sitemap = output + "/sitemap.xml";
const missing = new Set(pages.get(manifest.latest));
const xml = read(sitemap).replace(/<url>[\s\S]*?<\/url>\s*/g, (entry) => {
  const match = entry.match(/\/docs\/v\/([^/]+)\/([^<]*)<\/loc>/);
  if (!match) return entry;
  if (match[1] !== manifest.latest) return "";
  if (!missing.delete(match[2].replace(/\/$/, "")))
    throw Error("Unexpected or duplicate chapter in sitemap: " + match[2]);
  return entry;
});
if (missing.size)
  throw Error("Sitemap must include every stable chapter exactly once");
writeFileSync(sitemap, xml);

function redirect(alias: string, destination: string) {
  const url = relative(alias, destination) + "/";
  mkdirSync(alias, { recursive: true });
  writeFileSync(
    alias + "index.html",
    `<!doctype html><html lang="en"><meta charset="utf-8"><title>AIDE manual</title><meta name="robots" content="noindex"><script>location.replace("${url}"+location.search+location.hash)</script><meta http-equiv="refresh" content="0;url=${url}"><a href="${url}">Open manual</a></html>`,
  );
}
