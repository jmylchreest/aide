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
with direct publishing enabled. Recovery refuses to move `latest` backwards.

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
