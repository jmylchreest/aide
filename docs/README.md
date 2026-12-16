# AIDE website

Use Bun, Git, tar and Colophon v0.0.49 in a full checkout with tags. From this directory, run `bun run build` to generate the GitHub Pages artifact in `.site/public/`. The production build also creates redirects for old Docusaurus bookmarks.

## Compare AIDE themes

Run these commands in separate terminals from this directory. Each starts Colophon with an isolated project under `.preview/` and watches the local theme, shared files, content and development documentation.

| Theme | Command | Preview |
| --- | --- | --- |
| Console (production default) | `bun start` | [Open Console](http://127.0.0.1:8484/aide/preview/) |
| Lens | `bun run lens` | [Open Lens](http://127.0.0.1:8483/aide/preview/) |

Edit the home pages and interactions in `themes/lens/` and `themes/console/`. The common layouts, search, version selector and documentation styles live in `theme-common/`. The build copies AIDE Dots from `../contrib/fonts/`. Restart after changes to tags, configuration or the build script. Use the version menu to view Development when editing Markdown.

The two previews are local to AIDE. They use Colophon's generated chapter pages, per-edition indexes and live reload. Neither preview changes the theme selected for publication in `colophon.yaml`.

Open **Menu** in Lens or Console to try **Palette** and **Typography**. The controls live in `preview-tools/` and the additional fonts in `preview-fonts/`. To change the shipped defaults, edit the palette in `theme-common/site.js` and the fonts in `theme-common/site-fonts.css`.

Run `bun site.ts build console` or `bun site.ts build lens` to check a theme without the controls. The build fails if preview assets appear in the output.

## Edit the manual

Edit Markdown under `docs/` for the development edition at `/docs/v/next/`. Use one H1 for the title and relative Markdown links such as `../features/memory.md`. The overview uses `intro.md` and section introductions use `index.md`. The version menu stays on the same chapter where possible and labels links to the overview otherwise.

The home page and header use `LATEST` for the stable release number. Legal pages live in `content/`.

## Publish a release

Push a stable tag such as `v1.2.3` with the usual release process. The Pages workflow checks out the site from main with full history and uses the pinned Colophon setup action. It builds the manual on stable tag pushes and changes to the site. A manual deployment also picks up any missing tags. No snapshot commit is needed.

The last Docusaurus release, `v0.2.5`, supplies the list of previously published versions. For each historical and subsequent stable version, `site.ts` reads `docs/docs/` from the corresponding tag with `git archive`. The original tags contain Docusaurus frontmatter such as `slug: /` that Colophon's Git reader rejects. The build converts those files into Colophon revisions in the ignored staging directory and runs `colophon docs plan` before rendering.

The build lists development first internally so the last edition is the newest stable release. Colophon serves that release at `/docs/` and generates separate search indexes and permanent paths under `/docs/v/`. The build checks the default release, search manifest declarations, page counts and output paths before upload.

## Try a feature palette

Open **Menu → Palette** in either preview. Select a preset, edit a swatch or paste seven hex colours under **Edit colour array**. The order is Find, Import, Check, Decide, Tokens, Recall and Loom. The choice lasts for the tab session. Preset URLs such as `?palette=lagoon` also work in a new tab.

The Console renderer accepts `device(palette)`. Call `setPalette(palette)` to update the current page, including the wordmark, without replacing the controls. Change `defaultPalette` in `theme-common/site.js` to set the shared default. The wordmark sequences those same colours separately from the key layout.

To correct a released chapter, put the corrected Markdown under `errata/<version>/` using its path relative to `docs/`. Restart the preview after changing errata. Each correction applies only to that version. Edit the development chapter separately when the correction still applies.
