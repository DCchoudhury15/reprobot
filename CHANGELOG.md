# Changelog

## 0.2.1 - 2026-12-24

- `go install` works again. It fails with 0.2.0, because two files of the
  documentation had names that differ only in capital letters, and Go refuses
  that. The program is the same as in 0.2.0.
- CI now looks for such names.

## 0.2.0 - 2026-12-24

Security:

- Built with Go 1.26.12 and current packages. The 0.1.0 program has 31 known
  problems in Go and in packages it uses. This one has none. Please update.
- A check looks for known problems every Monday.
- [SECURITY.md](https://github.com/DCchoudhury15/reprobot/blob/main/SECURITY.md)
  says how to report a problem in reprobot itself.

New:

- **The service with Docker.** `deploy/setup.sh` and `docker compose up -d`
  start the database, the server and a worker on one machine. The setup makes
  a signing key and a first token.
- **A Docker image,** `ghcr.io/dcchoudhury15/reprobot`. It does not run as
  root, and it has everything that `serve`, `worker` and `signer` need.
- reprobot can pull public images on its own. Before, a machine without the
  `docker` command had to have every image already.

Better:

- `BUILD_FAILED` now says why: the exit code, a timeout, too little memory, or
  the name of the program that is missing after the build.
- `reprobot init` no longer lists the small test programs that CMake and Meson
  make for themselves.
- When the time runs out while git works, the error now says so. Before, it
  said `signal: killed`.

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
