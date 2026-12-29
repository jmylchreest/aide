# Release publication recovery

## When the final npm check times out

The GitHub release is already public at this point. If npm accepted the upload,
check both registry values before retrying. Set the version to the release under review.

```sh
version=0.4.0
npm view "@jmylchreest/aide-plugin@$version" version --prefer-online
npm view @jmylchreest/aide-plugin dist-tags.latest --prefer-online
```

Once both values match, rerun the failed **Publish to npm** job. It skips
versions already on the registry. If the version is visible but the channel
still differs, inspect the dist-tags and check for a newer release. Treat
an explicit publish failure separately and review the npm error first.

## When build artifacts have expired

Use the current `release.yml` workflow to finish npm publication for an existing
stable GitHub release when the original CI artifacts have expired:

```sh
gh workflow run release.yml --ref main -f recover_npm_tag=v0.2.1
```

The recovery path downloads the original main npm tarball, six binaries, and
`checksums.txt` from that release. It verifies the checksums and available GitHub
asset digests, checks package identities and dependency versions, and packs the
binary packages using manifests from the original tag. It does not rebuild
runtime code, move the tag, or replace GitHub release assets.

The normal publishing job then publishes binaries before the main package and
verifies registry availability. Publication uses GitHub OIDC without an npm token
fallback, so all seven npm packages must trust `jmylchreest/aide`, `release.yml`,
with direct publishing enabled. The workflow checks the current `latest`
on **all seven** packages before any upload, in both normal and recovery runs.
It publishes the main plugin only after all six platform packages resolve.
A separate npm distribution tag would require an additional trusted publisher
permission. The workflow uses the existing direct publication permission.

The publisher compares every executable and the plugin archive with the
GitHub release checksum manifest. It also verifies npm's SHA-512 integrity
before skipping any previously published version. Recovery allows different
compression of platform archives when all installed files and executable
bits agree. A checksum or contents mismatch stops publication. Investigate
the release before retrying.

To check an existing stable release without publishing, place the seven
npm tarballs in their artifact directories under `artifacts/` and the
release's `checksums.txt` at the repository root. Then run the verifier.

```sh
python3 .github/scripts/npm_release.py 0.4.4 --verify-only
```

Dispatch from the branch containing the workflow fix. Rerunning the original
failed run uses its original workflow, which does not pick up newer fixes.

Run the helper's integrity checks locally with:

```sh
python3 -m unittest discover -s .github/scripts -p 'test_*.py'
```

## Checking a release before publication

Stable publication requires a pushed `vMAJOR.MINOR.PATCH` tag. A manual run on
main can build a snapshot or recover npm packages. It cannot create a new stable
release. Keep the CI gate on the tagged revision. Integration tests and upgrade
rehearsals reuse artifacts only within their own workflow run.

The platform jobs compile and package their own files. Both publication jobs
then use `release_assets.py` to check all six targets, including Loom and Web,
every dynamic grammar and the plugin tarball. Stable releases also require six
platform npm packages. Only the GitHub downloads enter the checksum manifest.

To rehearse staging from a fresh checkout, download artifacts from a completed
build into `artifacts/` with one directory per artifact. Run from the repository
root with an unused `release/` directory name.

```sh
python3 -m unittest discover -s .github/scripts -p 'test_*.py'
python3 .github/scripts/release_assets.py 0.3.0
```

For a snapshot pass its full development version and `--snapshot`. Neither
command contacts the registry or publishes files.

## Exercise and promote the release catalog

Use the **Native AIDE harnesses** workflow for a branch rehearsal. See
[the local runner](../../docs/manual/getting-started/upgrading.md#rehearse-plugin-upgrades-without-publishing)
for Docker and Podman. A stable release invokes the same workflow with the
Linux amd64 binary, its packaged npm archive and the main npm plugin archive.
The test stage runs offline in a disposable container with no publishing
credentials. Local development profiles and the release catalog both have
to pass before the job exports `aide-marketplace.tar.gz`.

After npm verification the release workflow downloads the catalog and checksum
manifest from the same GitHub tag. It creates or fast-forwards the dedicated
`marketplace` branch using the workflow token. Branch protection must permit
that update. A retry of an identical tree at the same version is safe. A
changed tree at the same version, an older version or a concurrent update
fails promotion. Keep the published archive intact and rerun the failed job.
Npm recovery for a tag that predates the catalog skips promotion. The repository
default branch remains a source checkout. Existing subscriptions require an
explicit change of source to follow the release catalog.
