# Releasing reprobot

A release is one Git tag, `vX.Y.Z`. Pushing it starts
[.github/workflows/release.yml](.github/workflows/release.yml), which:

1. checks that the tag is a version and that `CHANGELOG.md` has notes for it,
2. runs every CI check,
3. builds the static binary for linux/amd64 and runs a real CVE with it,
4. pushes the Docker image `ghcr.io/dcchoudhury15/reprobot:X.Y.Z` (and
   `:latest`),
5. creates the GitHub release with the binary, `checksums.txt` and the notes,
6. installs that version with `go install` from the public Go proxy, the way a
   user would, and runs the same CVE again.

Nothing is published unless steps 1 to 3 pass.

## Steps

1. Make sure CI is green on `main`.

2. Add a `## X.Y.Z - YYYY-MM-DD` section at the top of `CHANGELOG.md` and
   check it. This prints the notes of the release:

   ```sh
   scripts/release-notes.sh vX.Y.Z
   ```

3. Commit, push to `main` and wait for CI to pass.

4. Tag that commit and push the tag:

   ```sh
   git tag -a vX.Y.Z -m "reprobot vX.Y.Z"
   git push origin vX.Y.Z
   ```

5. Watch the run on the Actions tab, or with `gh run watch`.

6. After the **first** release with an image only: a new package can start out
   private. Open its page (your GitHub profile, then Packages, then
   `reprobot`), and set the visibility to public under Package settings.

A tag like `v0.2.0-rc.1` makes a pre-release. It needs a section too.

## If something fails

- **Steps 1 to 3 of the workflow fail.** Nothing was published. Delete the tag
  (`git push origin :refs/tags/vX.Y.Z` and `git tag -d vX.Y.Z`), fix the
  problem and tag again.
- **A job fails for an outside reason**, like a network error. Run it again:
  `gh run rerun <run id> --failed`.
- **Anything after that.** The Go checksum database may have recorded the
  version, and Go users would get errors if the tag moved. Never move or reuse
  the tag. Fix the problem and release the next patch version.
