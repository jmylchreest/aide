# AIDE website

Use Bun, Git, tar and the latest stable Colophon release in a full checkout with tags. From this directory, run `bun run build` to generate the GitHub Pages artifact in `.site/public/`. The production build also creates redirects for old Docusaurus bookmarks.

## How the build works

From the repository root, run `cd docs && bun run build`. The script in `package.json` starts `site.ts`. It reads `colophon.yaml`, prepares a temporary Colophon project in `.site/` and runs `colophon docs plan` followed by `colophon build` there. GitHub Pages uploads `.site/public/` after the script checks the output and adds redirects.

| Edit here, relative to this directory | Published result |
| --- | --- |
| `manual/` | Development chapters at `/docs/v/next/` |
| `manual/descriptions.json` | Chapter summaries for search and social previews, keyed by slug |
| `errata/<version>/` | Corrections to that release only |
| `content/` | Dashboard and legal pages |
| `themes/` | Shared layouts and the Console and Lens themes |
| `preview/` | Local design tools and extra fonts, excluded from production |

The ignored directories `.site/` and `.preview/` contain generated files. Keep the tracked `preview/` directory for the design tools.

The manual directory in `colophon.yaml` names both the source directory and its counterpart in the temporary project. The script fills the empty version list in the generated config. To inspect the resolved project, run `cd .site && colophon docs plan` after a build.

The sitemap lists the latest stable manual and standalone pages. Every released chapter has its own canonical URL and links to other editions. Development pages use `noindex`. The version selector and AIDE search still cover every edition.

## Compare AIDE themes

Run these commands in separate terminals from this directory. Each starts Colophon with an isolated project under `.preview/` and watches the local theme, shared files, content and development documentation.

| Theme | Command | Preview |
| --- | --- | --- |
| Console (production default) | `bun start` | [Open Console](http://127.0.0.1:8484/aide/preview/) |
| Lens | `bun run lens` | [Open Lens](http://127.0.0.1:8483/aide/preview/) |

Edit the home pages and interactions in `themes/lens/` and `themes/console/`. The common layouts, search, version selector and documentation styles live in `themes/shared/`. The build copies AIDE Dots from `../contrib/fonts/`. Restart after changes to tags, configuration or the build script. Use the version menu to view Development when editing Markdown.

The two previews are local to AIDE. They use Colophon's generated chapter pages, per-edition indexes and live reload. Neither preview changes the theme selected for publication in `colophon.yaml`.

Open **Menu** in Lens or Console to try **Palette** and **Typography**. The controls live in `preview/tools/` and the additional fonts in `preview/fonts/`. To change the shipped defaults, edit the palette in `themes/shared/site.js` and the fonts in `themes/shared/site-fonts.css`.

Run `bun site.ts build console` or `bun site.ts build lens` to check a theme without the controls. The build fails if preview assets appear in the output.

## Update the recordings

The [demo gallery](https://jmylchreest.github.io/aide/demos/) uses
`preview/demos/recordings.json` for chapter links, titles and timings.
Run `bun start` to preview it. The first build downloads the media release
and caches the verified archive under `.site/`. For an offline build set
`AIDE_DEMO_ARCHIVE` to a local copy of the same tar file.

For a new edition, put only the reviewed `demo-N.mp4`, `demo-N.webp` and
`demo-N.vtt` files at the root of `demos.tar`. Publish it under a new
`demo-media-*` release tag, update the tag and SHA-256 in
`preview/demos/stage.ts`, and refresh the JSON timings from the encoded
chapters. Preserve existing keys and slugs so shared links keep working.
Keep captures, credentials, Director logs and generated videos outside Git.

## Edit the manual

Edit Markdown under `manual/` for the development edition at `/docs/v/next/`. Use one H1 for the title and relative Markdown links such as `../features/memory.md`. The overview uses `intro.md` and section introductions use `index.md`. The version menu stays on the same chapter where possible and labels links to the overview otherwise.

The home page and header use `LATEST` for the stable release number. Legal pages live in `content/`.

To correct a released chapter, put the corrected Markdown under `errata/<version>/` using its path relative to `manual/`. Restart the preview after changing errata. Each correction applies only to that version. Edit the development chapter separately when the correction still applies.

## Publish a release

Push a stable tag such as `v1.2.3` with the usual release process. Pages accepts deployments from `main` only. Site changes on `main` deploy immediately. After a successful tag build, the Pages workflow runs from `main` and checks whether the live site already includes the same checkout and stable tags. If the earlier build missed the tag, or the live revision is unavailable, it rebuilds all editions with full Git history.

To force a rebuild, run **Deploy Documentation** on `main` manually. No snapshot commit is needed.

The last Docusaurus release, `v0.2.5`, supplies the list of previously published versions. For each release, `site.ts` reads `docs/manual/` from the corresponding Git tag with `git archive`. Older tags use `docs/docs/`. The original tags contain Docusaurus frontmatter such as `slug: /` that Colophon's Git reader rejects. The build converts those files into Colophon revisions in the ignored staging directory and runs `colophon docs plan` before rendering.

The build lists development first internally so the last edition is the newest stable release. Colophon serves that release at `/docs/` and generates separate search indexes and permanent paths under `/docs/v/`. The build checks the default release, search manifest declarations, page counts and output paths before upload.

## Try a feature palette

Open **Menu → Palette** in either preview. Select a preset, edit a swatch or paste seven hex colours under **Edit colour array**. The order is Find, Import, Check, Decide, Tokens, Recall and Loom. The choice lasts for the tab session. Preset URLs such as `?palette=lagoon` also work in a new tab.

The Console renderer accepts `device(palette)`. Call `setPalette(palette)` to update the current page, including the wordmark, without replacing the controls. Change `defaultPalette` in `themes/shared/site.js` to set the shared default. The wordmark sequences those same colours separately from the key layout.
