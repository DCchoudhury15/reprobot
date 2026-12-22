# Changelog

## 0.1.0 - 2026-12-22

First release.

- `reprobot run` builds the exact commit a report names, runs its proof of
  concept in a sealed-off container several times and says whether it really
  crashed, as claimed or in another way. ASan and UBSan with gcc and clang,
  MSan with clang.
- A report cannot fake a crash: the verdict comes from a watcher outside the
  program, a secret log directory and a secret exit code, never from stdout or
  stderr.
- `--fix COMMIT` checks that a fix works. `--bisect GOOD` finds the commit
  that added the bug.
- `reprobot init` writes a first `project.yaml` for a repository.
- `reprobot serve` and `reprobot worker` run it as a service: HTTP API with
  tokens and rate limits, result pages, duplicate grouping, and a GitHub App
  for private vulnerability reports.
- Signed results (`keygen`, `--sign-key`, `verify`), also from a separate
  `reprobot signer` process that runs no reports.
- Tested on nine fixed CVEs in libxml2, jq, curl and PCRE2: each one
  reproduces on the vulnerable commit and is gone on the fix commit.

The crash check runs on Linux on amd64 only.
