<p align="center">
  <img src="docs/img/banner.svg" alt="reprobot: checks security reports by running them" width="100%">
</p>

<p align="center">
  <a href="https://github.com/DCchoudhury15/reprobot/actions/workflows/ci.yml"><img src="https://github.com/DCchoudhury15/reprobot/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
  <img src="https://img.shields.io/badge/go-1.26-6aa3cf" alt="Go 1.26">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache%202.0-c8a45c" alt="Apache 2.0"></a>
  <a href="https://reprobot-two.vercel.app"><img src="https://img.shields.io/badge/site-live-4fb58d" alt="site"></a>
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#tested-on-real-cves">Real CVEs</a> ·
  <a href="https://dcchoudhury15.github.io/reprobot/">Documentation</a> ·
  <a href="https://dcchoudhury15.github.io/reprobot/docker/">Run it as a service</a> ·
  <a href="docs/DESIGN.md">Design</a>
</p>

---

Open source projects get more security reports than they can read, and many
are generated reports about bugs that do not exist. On paper, a well written
fake and a real bug look the same.

**reprobot does not read the report. It runs it.** It builds the exact commit
with sanitizers, runs the proof of concept sealed off from everything, and
tells you whether it really crashed.

<p align="center">
  <img src="docs/img/run.svg" alt="reprobot run output: REPRODUCED_AS_CLAIMED, crashed in 3 of 3 runs" width="100%">
</p>

## How it works

<p align="center">
  <img src="docs/img/how.svg" alt="1 a report comes in, 2 build that commit, 3 run it sealed off, 4 give a verdict" width="100%">
</p>

- **The reporter** only sends data: a commit, a command, input files and the
  crash they claim. They pick a build profile by name and cannot touch a
  single build flag.
- **The maintainers** write one `project.yaml`: the repo, the build image and
  the sanitizer builds. `reprobot init` writes a first one for them.
- **Each run** gets no network, a read-only filesystem, no Linux capabilities,
  and CPU, memory and time limits. `repeat` is 5 by default, and several runs
  go at the same time (`--parallel N` to choose).
- **One budget for the machine.** Every build and run waits for its CPU and
  memory limits to fit in the CPUs and memory of the Docker host, so many
  checks at once fill a big machine and never overload a small one.
- **On a terminal** `reprobot run` says when a build takes more than a
  second, when it starts the fix run, and each bisect step. In a pipe or a
  log it prints only the result.

<details>
<summary><b>What a reporter sends</b> (a real libxml2 CVE)</summary>

```yaml
version: 1
project: libxml2
commit: cb1b8b8516ade9add9f63fa0e39eaa3bc7034828
profile: asan
run:
  cmd: ["bin/xmllint", "--noout", "--schema", "poc/poc.xsd", "poc/poc.xml"]
  repeat: 3
files: [poc.xsd, poc.xml]
claim:
  sanitizer: address
  kind: SEGV
  frame: xmlSchemaFixupComplexType
```

Bugs in network clients can add up to 4 scripted TCP servers on loopback
(`run.servers`): read a line, send a listed file, wait, close. Each run
gets its own copy of the servers, so runs stay independent and still go
at the same time.
</details>

<details>
<summary><b>What the maintainers set once</b></summary>

```yaml
version: 1
id: tinyparse
repo: https://example.org/tinyparse.git
image: gcc:15
profiles:
  asan:
    build: make CFLAGS="-fsanitize=address -g -O1 -fno-omit-frame-pointer"
    outputs: [tinyparse]
limits: {cpus: 1, memory_mb: 1024, build_timeout_seconds: 300}
```

A profile can also set `rebuild`, usually the `make` part of `build`. Then
the next commit is built in the tree an earlier build left, with only the
changed files rewritten, so make compiles only what changed. If `rebuild`
fails, the commit is built again from a clean tree, and only that result
counts.
</details>

## Verdicts

| | State | Meaning |
|---|---|---|
| 🔴 | `REPRODUCED_AS_CLAIMED` | crashed, with the claimed kind and frame |
| 🟣 | `REPRODUCED_DIFFERENT` | crashed, but not the way the report says |
| 🟢 | `NOT_REPRODUCED` | no run crashed |
| 🟡 | `FLAKY` | some runs crashed, some did not |
| 🔵 | `TIMEOUT`, `OOM` | hit a limit; may be a real hang, never called fake |
| ⚪ | `BUILD_FAILED`, `INVALID_INPUT` | the input could not be tested |
| ⚪ | `OUT_OF_SCOPE` | the claim is not a crash, so running it cannot test it |

**Duplicates.** Every crash gets a signature (kind plus the top 3 project
frames) and a crash line (the function plus the source text of the line).
Same signature and same line is a duplicate. Same signature on a different
line is shown as "same stack, different line", because that is often a
second bug.

## Why a report cannot fake a crash

Many programs echo bad input in their error messages, so a reporter could
make a fake sanitizer report show up on stderr. reprobot never reads crashes
from stdout or stderr. A crash counts only when all of these hold:

- 🔒 the command is a program the maintainers build, not a script from the report
- 🗝️ the sanitizer writes its report into a log directory that is secret and new for every run
- 🎲 the program exits with an exit code that is also secret and new for every run
- 👀 a watcher outside the program (ptrace, as PID 1 of the run container) sees the exit come from the sanitizer runtime, not from `exit()` in libc, and the report is in the log file of the program's own pid

Before anything is built, a static check also looks for the functions, files
and `file:line` references the report names, in the code at that commit.

## Tested on real CVEs

Nine fixed CVEs in libxml2, jq, curl and PCRE2. Each report is run on the last
vulnerable commit, then again on the fix commit. Only the commit changes.

| Project | Bug | Crash | Vulnerable commit | Fix commit |
|---|---|---|---|---|
| libxml2 | CVE-2025-49794 | heap-use-after-free | 🔴 reproduced | 🟢 gone |
| libxml2 | CVE-2025-49795 | SEGV | 🔴 reproduced | 🟢 gone |
| libxml2 | CVE-2025-49796 | SEGV | 🔴 reproduced | 🟢 gone |
| libxml2 | CVE-2025-24928 | stack-buffer-overflow | 🔴 reproduced | 🟢 gone |
| libxml2 | CVE-2023-28484 | SEGV | 🔴 reproduced | 🟢 gone |
| jq | CVE-2023-50246 | heap-buffer-overflow | 🔴 reproduced | 🟢 gone |
| jq | CVE-2023-50268 | stack-buffer-overflow | 🔴 reproduced | 🟢 gone |
| curl | CVE-2022-42915 | double-free | 🔴 reproduced | 🟢 gone |
| PCRE2 | CVE-2026-86145 | heap-buffer-overflow | 🔴 reproduced | 🟢 gone |

Nine fake reports, including a pasted sanitizer report that `xmllint` echoes
back on stderr, all give 🟢 `NOT_REPRODUCED`. A clean build takes about 20
seconds and a check on a cached build about half a second: the runs go at
the same time, and reprobot talks to Docker's API directly. With `rebuild`
set, a fix commit builds in 1 to 5 seconds from its vulnerable commit's
tree, and the whole eval runs in 200 s instead of 464 s.
Full results: [libxml2](eval/libxml2/RESULTS.md), [jq](eval/jq/RESULTS.md), [curl](eval/curl/RESULTS.md), [PCRE2](eval/pcre2/RESULTS.md) · [how the eval works](eval/README.md)

## Quick start

Needs Linux on amd64, git and Docker. This gets the latest release and checks
a real report, a heap overflow in jq (CVE-2023-50246). The first run also
pulls the build image (gcc) and builds jq:

```sh
git clone https://github.com/DCchoudhury15/reprobot && cd reprobot
curl -fsSL https://github.com/DCchoudhury15/reprobot/releases/latest/download/reprobot_linux_amd64.tar.gz | tar -xz reprobot
./reprobot run --project eval/jq/project.yaml eval/jq/cve-2023-50246/repro.yaml
```

The program is one file and works from any directory, so put it on your
`PATH`. You can also build it with Go 1.26:

```sh
CGO_ENABLED=0 go install github.com/DCchoudhury15/reprobot/cmd/reprobot@latest
```

`CGO_ENABLED=0` is needed: the program is also the crash check inside every
run container, and only a static binary runs in any image.

No `project.yaml` yet? `reprobot init` writes one. It picks the build
(autotools, a configure script, CMake, Meson or a Makefile), writes ASan and
UBSan profiles, builds once in the sandbox and lists the programs the build
made as the outputs:

```sh
reprobot init --repo https://github.com/jqlang/jq.git \
  --configure "--with-oniguruma=no" --cflags "-std=gnu17" > project.yaml
```

Most projects need an option or two of their own (`--configure`,
`--cflags`). On the four projects in the eval, one or two options were
enough: jq (the two above), libxml2 (`--without-python`), curl
(`--without-ssl`) and pcre2 (none). Each file it wrote reproduced that
project's CVE in 3 of 3 runs and gave `FIXED` on the fix commit. Check the
file before you use it: the outputs should be only the programs reproducers
run.

Exit codes of `run`: `0` reproduced as claimed, `1` any other verdict, `2`
usage error, `3` infrastructure error. Add `--json` for the full result.
Builds are kept in the cache; `reprobot cache prune` removes the ones no
check has used for 30 days.

**Check a fix.** Add `--fix COMMIT` to run the same report again on the
commit that claims to fix it:

```sh
reprobot run --project project.yaml --fix 71c2ab5 repro.yaml
```

```
fix:       FIXED
reason:    crashed on c9a5156, no crash on 71c2ab5
```

The fix commit is built while the report runs, so the check takes about one
build, not two. On a machine with fewer than 4 CPUs nothing is built ahead,
and there `rebuild` helps: the fix builds from the report commit's tree
(jq: 38 s without `rebuild`, 20 s with it).

`FIXED` means it crashed on the report commit and not on the fix.
`NOT_FIXED` means it still crashes there. `CANNOT_TELL` means one side gave
no usable answer, for example the report did not reproduce or the fix did
not build. The exit code is `0` only for `FIXED`. With `--sign-key` the
whole fix check is signed. The service does the same when a report is sent
with a `fix_commit` field (see [Send a report over HTTP](https://dcchoudhury15.github.io/reprobot/send-a-report/)).

**Find the commit that added the bug.** Add `--bisect GOOD`, where GOOD is
an older commit on the main line that does not have the bug:

```sh
reprobot run --project project.yaml --bisect v1.0 repro.yaml
```

```
== bisect ==
  4165f8ec5a3d  good  NOT_REPRODUCED         no crash
  a0f75c61bdbf  skip  BUILD_FAILED           BUILD_FAILED (profile "asan" did not build at a0f75c6: exit code 2), so this commit cannot tell
  607c6e288e46  good  NOT_REPRODUCED         no crash
  f91a4ca1f504  good  NOT_REPRODUCED         no crash
  bdabb7597820  good  NOT_REPRODUCED         no crash
  b8af2fa0830f  bad   REPRODUCED_AS_CLAIMED  the same crash

bisect:    FOUND
reason:    the crash first appears in b8af2fa; its parent bdabb75 has no crash
first bad: b8af2fa0830f60421213cc5bde174b53248f07f2
last good: bdabb7597820553f591909957b99461d960525dd
```

It runs the report on GOOD first, then halves the commits between GOOD and
the report commit. A commit counts as bad only with the same crash as on the
report commit; a commit that does not build, times out or crashes another
way is skipped. `FOUND` names the exact commit. `RANGE` means skipped
commits hide it, and gives the last good and first bad commit around them.
`CANNOT_TELL` means the bisect could not start, for example the crash is
already on GOOD. While one commit runs, the two it may try next are built,
so most steps find their build ready, and with `rebuild` most of those
builds start from a nearby tree (jq, 10 steps: 145 s without `rebuild`,
109 s with it, same steps and same answer). The exit code is `0` only for `FOUND`. The service does the
same with a `good_commit` field.

## Run it as a service

`reprobot serve` takes reports over HTTP and shows result pages.
`reprobot worker` runs them. Both share one Postgres database. With Docker,
this starts all three on one machine:

```sh
cd deploy
./setup.sh             # makes the settings, a signing key and a first token
docker compose up -d
```

- 🎫 **API tokens.** Reporters see only their own reports; maintainers see their projects.
- ⏱️ **Rate limits.** Each token can send 20 reports an hour by default.
- 🔁 **Safe retries.** The same `Idempotency-Key` never creates a second report.
- ⚡ **No polling.** `GET /v1/reports/{id}?wait=50` answers as soon as the verdict is ready.
- ✍️ **Signing.** Workers can sign every result, and the API serves the public key.
- 🐙 **GitHub App.** Private vulnerability reports on GitHub are checked, and the verdict is posted back as a comment on the advisory.

Setup: [with Docker](https://dcchoudhury15.github.io/reprobot/docker/) or [by hand](https://dcchoudhury15.github.io/reprobot/service/). All requests: [HTTP API](https://dcchoudhury15.github.io/reprobot/reference/api/).

## Signed results

A signed result lets anyone check a verdict without running it again, for
example once it is pasted into an advisory. The signature covers the verdict
and the exact commit, build image and reproducer it was tested with.

```sh
reprobot keygen keys/        # keys/signing.key (keep) and keys/signing.pub (publish)
reprobot run --project project.yaml --sign-key keys/signing.key repro.yaml > result.json
reprobot verify --key keys/signing.pub result.json
```

It is a standard [DSSE](https://github.com/secure-systems-lab/dsse) envelope
signed with Ed25519, so other DSSE tools can check it too. In the service,
`reprobot signer` can hold the key on a machine that runs no reports, so a
sandbox escape cannot reach it (see [Keep it running](https://dcchoudhury15.github.io/reprobot/operations/)).

## Status

Early. What works and what is next:

- ✅ CLI, sandboxed builds and runs, ASan and UBSan with gcc and clang, MSan with clang
- ✅ crash signatures, crash lines and duplicate grouping
- ✅ static claim check and loopback test servers
- ✅ service with tokens, per-token access and rate limits
- ✅ signed results
- ✅ fix check, in the CLI (`--fix`) and the service (`fix_commit`)
- ✅ bisect to the first commit with the crash, in the CLI (`--bisect`) and the service (`good_commit`)
- ✅ GitHub App code for private vulnerability reports (tested against GitHub's documented payloads; not yet run with a registered App)
- ⬜ OSS-Fuzz project import
- ⬜ gVisor as the default sandbox

## Development

```sh
go test ./...                            # unit and database tests (needs Docker)
go test -tags e2e ./internal/runner/     # real sanitizer builds in the sandbox
go test -tags eval -timeout 60m ./eval/  # the real CVE evaluation
```

See [CONTRIBUTING.md](CONTRIBUTING.md). To report a security problem in
reprobot itself, see [SECURITY.md](SECURITY.md).

## License

Apache License 2.0. See [LICENSE](LICENSE).
