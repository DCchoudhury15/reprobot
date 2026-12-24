# reprobot design

reprobot checks security reports by running them. A reporter sends a small
file that says which commit to build and how to trigger the bug. reprobot
builds that commit with sanitizers, runs the proof of concept in a sandbox,
and writes down what really happened. Maintainers read the result before they
read the report.

Two rules drive everything:

1. Trust only what happens when the code runs, never the text of the report.
2. Never run reporter input outside a sandbox.

No language model makes any decision in this system.

## Inputs

### Reporter file: `repro.yaml`

```yaml
version: 1
project: tinyparse          # id of a project known to reprobot
commit: 3f2a9c1             # exact commit or tag
profile: asan               # name of a build profile; maintainers define it
run:
  cmd: ["bin/tinyparse", "poc/input.bin"]
  timeout_seconds: 30       # per run, default 30, max 300
  repeat: 5                 # how many times to run, default 5, max 20
files:                      # paths relative to repro.yaml, mounted read-only
  - input.bin
claim:
  sanitizer: address        # address | undefined | memory | none
  kind: heap-buffer-overflow
  frame: parse_header       # optional: function the reporter says crashes
  text: |                   # optional: the free text of the report
    ...
```

Paths in `run.cmd` are relative to the run directory inside the sandbox:
`bin/` holds the build outputs, `poc/` holds the reporter files.
`run.cmd[0]` must be one of the profile outputs (`bin/<output>`). A shell or
any other program from the image is rejected, because it would let the
reporter print anything.

### Maintainer file: project config

Build profiles belong to the maintainers. The reporter only picks a profile
by name, so a reporter cannot change build flags or patch the source.

```yaml
version: 1
id: tinyparse
repo: https://example.org/tinyparse.git   # git URL or local path
image: gcc:15                             # build and run image
profiles:
  asan:
    build: make CFLAGS="-fsanitize=address -g -O1 -fno-omit-frame-pointer"
    rebuild: make CFLAGS="-fsanitize=address -g -O1 -fno-omit-frame-pointer"  # optional
    outputs: [tinyparse]                  # copied into bin/
    env:
      ASAN_OPTIONS: detect_leaks=0:symbolize=1
limits:
  cpus: 2
  memory_mb: 2048
  build_timeout_seconds: 900
```

## Pipeline

1. **Intake.** Validate `repro.yaml`, store it, queue a job. The job key is
   the report id plus a hash of the reproducer, so a retried submit does not
   create a second job. Workers hear of the new job at once (a Postgres
   notification) and claim it through an index that holds only the jobs
   still to run, so finished jobs never slow a claim down. Each worker
   claims from one loop, and only while it has a free job slot, so the
   load on the database grows with the number of workers, not with the
   number of slots. A client that waits for the verdict (`?wait=`) is
   answered from a second notification, sent when the job finishes.
2. **Claim check.** Cheap, no build. Look for function names, file paths and
   `file:line` references in the claim and check that they exist at that
   commit with `git grep`. A report that cites code that does not exist is
   flagged right away.
3. **Build.** Cache key = sha256 of project id, commit, profile name, profile
   content and image digest. On a hit, reuse the outputs. On a miss, build in
   a sandbox with no network. The source is fetched before the build starts.
   Checks of one project at the same time share git fetches: a check that
   waited for the mirror lock skips its own fetch when another one began
   after it asked, and a full commit id the mirror already has is read
   without the lock at all.
   A build that fails is remembered for 10 minutes in the process, so a fix
   check or a bisect that asks for it again does not build it twice. A build
   that hit its time or memory limit is not remembered: it may pass when the
   machine is less busy.

   A profile may also set `rebuild`, usually just the `make` part of
   `build`. Then the source tree a build leaves, object files and all, is
   kept (up to 3 per profile and image). The next build of that profile
   takes the kept tree whose commit differs least from its own, rewrites
   only the files that differ between the two commits, and runs `rebuild`
   there, so make compiles only what changed. Files that did not change
   keep their old times. The rewrite goes through an `os.Root` on the tree
   and refuses paths under a symlink, so nothing a build left in the tree
   can make reprobot write outside it. A tree more than 500 changed files
   away is not used: big jumps are where an incremental build is most
   likely to miss a build system change. When `rebuild` fails, the commit
   is built again from a clean tree with `build`, and only that result
   counts, so a stale tree can never turn a good commit into
   `BUILD_FAILED`. The result names the commit a build started from
   (`build_rebuilt_from`). A rebuild must give what `build` would; a
   project whose build does not track its dependencies should not set it.
4. **Run.** Every run gets a fresh sandbox: no network, read-only root,
   tmpfs for scratch, CPU, memory, pid and time limits, all capabilities
   dropped, no new privileges. Run `repeat` times. Several runs go at the
   same time, since each has its own container and report channel: by
   default as many as fit in the budget below (`--parallel N` sets it).
   For a report with loopback servers, each run gets its own helper
   container that runs them, and the program shares only that helper's
   network namespace, so runs never see each other's connections and
   still go at the same time. The next run's helper starts while the
   current run goes, so its start costs nothing when runs go one at a
   time. A helper is locked down like a run (no network beyond loopback,
   no capabilities, read-only root, user nobody, 256 MB, 64 pids, 1 CPU),
   and its 256 MB counts in the run's share of the budget. reprobot starts
   every container through the Docker Engine API (the docker command only
   as a fallback).

   **The budget.** One reprobot process has one budget: the CPUs of the
   Docker host and its memory less a tenth (at least 1 GB stays free).
   Every run and every build waits until its CPU and memory limits fit,
   and gives them back when its container is gone. Requests are served in
   the order they came, so a big build is never passed over by small runs,
   and nothing is held while waiting, so nothing can deadlock. Limits
   count in full, not what a container happens to use: a proof of concept
   is untrusted and may fill its memory limit on purpose, and many of them
   at once must not push the host out of memory. A worker with
   `--concurrency 0` takes as many jobs as there are default-size
   containers (2 CPUs, 2048 MB) in the budget, at least 2.
5. **Analyze.** Parse the sanitizer report (ASan, UBSan, MSan) from the report
   channel described below, never from stdout or stderr. Build a crash
   signature from the crash kind and the top 3 frames that belong to the
   project (skip sanitizer runtime and libc frames). Compare with the claim.
6. **Dedup.** Look the signature up for the project. Same signature means
   same bug, with one refinement: the runner also reads the source line of
   the top project frame at that commit and hashes the function plus that
   line's text (whitespace collapsed) into a crash site. Two reports with
   the same signature but different sites crash on different lines of the
   same function, so they are listed as related (same stack, different
   line), not as duplicates. A report without a site (the line could not be
   read) matches either way. The line text, not the line number, is used so
   the same bug at another commit keeps its site. The lookup reads one
   index in report order and stops at the 100 reports a list shows, so a
   report page costs the same with a million reports as with ten.

## Result states

| State | Meaning |
|---|---|
| `REPRODUCED_AS_CLAIMED` | crashed with the claimed kind (and frame, if given) |
| `REPRODUCED_DIFFERENT` | crashed, but not as the claim says |
| `NOT_REPRODUCED` | no run crashed |
| `FLAKY` | some runs crashed, some did not |
| `TIMEOUT` | runs hit the time limit; may be a real hang bug, not called fake |
| `OOM` | runs hit the memory limit; same note as timeout |
| `BUILD_FAILED` | the profile did not build at that commit |
| `INVALID_INPUT` | bad file, unknown project or profile, missing commit |
| `OUT_OF_SCOPE` | the claim is not a crash (claim.sanitizer is `none`) |

A real logic bug must never be labelled fake. reprobot only judges claims it
can test.

## Fake reports

The reporter controls the input. If the program echoes its input (many
parsers print bad input in error messages), a reporter could paste a real
sanitizer report into the input and make it appear on stderr. So reprobot
never reads crashes from stdout or stderr. Each run gets:

- a fresh out dir mounted at `/work/out`, mode 0711, so the run user can
  enter it but not list it;
- inside it, a subdir with a random 128-bit name, mode 2733 (anyone may
  create files, only reprobot may list; setgid so reprobot can read files
  the run user owns);
- `log_path` pointing the sanitizer into that subdir and a random
  sanitizer `exitcode` (64 to 120), both appended last to `ASAN_OPTIONS`,
  `UBSAN_OPTIONS` and `MSAN_OPTIONS` so they win over the profile.

A crash counts only when a report file exists in the secret subdir and the
exit code equals the secret one. Log files are opened without following
symlinks and without blocking on FIFOs, because the run user owns them.

### The crash check from outside the process

The secret log dir and exit code reach the sanitizer through the
environment, so the program under test can read them too. That does not
matter for programs that only parse the reporter's input (`xmllint`, image
decoders, most fuzz targets): the input cannot run code, it can only be
echoed. It does matter when the input is a program, such as a script for an
interpreter: the script can read the options, write a fake report into the
secret dir and exit with the secret code.

So every run starts under `reprobot-watch` (`internal/watch`), a static
binary mounted read-only into the run container as PID 1. A static
`reprobot` is its own watcher: a copy of it, named after the hash of its
content, is mounted at `/reprobot-watch`, and `reprobot` started under that
name runs the watcher. A `reprobot` that links libc is built from the source
tree instead (`cmd/reprobot-watch`), because a dynamic binary needs the
image's libc to match. It starts the command as a ptrace child and stops each
thread of the program as it exits. A sanitizer ends a process from its own
runtime: `__sanitizer::internal__exit` calls `exit_group` with the exitcode.
At the exit stop the watcher reads the registers and the memory map and
checks:

- the call is `exit_group`, from a thread of the program, with the secret
  exit code;
- the instruction is in a shared sanitizer runtime (`libasan.so`,
  `libubsan.so`, `libclang_rt.asan-*.so`, ...), or in a function of the
  `__sanitizer` namespace inside the program (a static runtime, found by
  its ELF symbol);
- the code is not mapped from a place the program can write to (`/tmp`,
  `/dev/shm`, the out dir, the reporter files) or from a deleted file.

Once the program has exited the watcher kills every process left, then
writes its verdict (`watch.json`: pid, exit status, whether the exit came
from the sanitizer, and why) into the secret dir, removing any file the
program planted under that name. A crash then also needs the verdict to say
it came from the sanitizer, and the report must be in `asan.<pid>` or
`ubsan.<pid>` for the program's own pid. With no verdict (the run was
killed at the time limit) a report is not counted. If the watcher itself
fails (ptrace not allowed) the run is an infrastructure error, not a
verdict.

The program cannot change the verdict: it cannot kill PID 1 of its pid
namespace (the kernel drops such signals, and the watcher takes every
catchable one), it cannot read or write the watcher's memory (the watcher
makes itself non-dumpable), and the verdict is written only when no other
process is left. Before the watcher, a script that forged a report gave
`REPRODUCED_AS_CLAIMED` on a commit with no bug; `TestE2EScriptForgedReportIsCaught`
now gives `NOT_REPRODUCED`, with the note "exit_group was called from _exit
in .../libc.so.6".

### What this does not cover

A program that can run native code (an FFI, loading a shared library it
wrote) can call the sanitizer's own report function and get a real report
with a real exit from the runtime. No check, inside or outside the process,
can tell that from a real crash, because it is one. So profiles whose input
can run native code are still not supported, and a maintainer should not
add one.

Hiding the options after start-up was also tried (a preloaded library that
removes them from the environment once the sanitizer has read them). It
breaks UBSan, which reads its options at the first report, so the report
and exit code are lost.

MemorySanitizer (clang only) restarts a program with address space
randomization off when the random layout clashes with its shadow memory.
On kernels with high entropy (`vm.mmap_rnd_bits` 32, Ubuntu 23.10 and
later) that is about 6 starts in 10, and Docker's seccomp filter blocks
the `personality` call it needs, so the sanitizer stops with a CHECK
failure before the program runs. The runner sees that failure (only with a
real exit from the sanitizer runtime, so a program cannot fake it) and
starts the run again in a new container, up to 30 times. If the program
never starts it is an infrastructure error, never "no crash". Setting
`vm.mmap_rnd_bits=28` on the host avoids the restarts.

The watcher reads registers for linux/amd64 only. On other platforms it
reports an error and the run fails rather than giving a verdict. It has not
been tried under gVisor (`runsc`), which implements ptrace itself.

## Sandbox

v0 uses Docker. It uses the gVisor runtime (`runsc`) when it is installed and
falls back to `runc` with hardening flags when it is not. Firecracker on bare
metal comes later.

reprobot talks to the Docker Engine API on its unix socket (`DOCKER_HOST`
when it is a `unix://` address, else `/var/run/docker.sock`). A container's
life (create, attach, start, wait, inspect, remove) is six requests on one
process instead of four `docker` commands, which takes about 310 ms instead
of 560 ms per container. When `DOCKER_HOST` points elsewhere, a docker
context other than the default is in use, or `REPROBOT_DOCKER_CLI=1` is set,
it drives the `docker` command instead. Both make the same container, and
CI runs the sandbox tests both ways. Missing images are pulled with the
`docker` command, because it has the logins for private registries. Where it
is not installed, as in reprobot's own image, the daemon is asked to pull,
which works for every public image.

An image can declare a `VOLUME`. Docker then mounts a new directory of the
host's disk there, writable and without a size limit, also when the root is
read-only. reprobot looks these paths up and mounts them read-only, with the
image's files still in them, so a program can only write to `/tmp` and to
its own output directory. The volumes are removed with the container.

Workers hold one secret at most: the signing key, when they run with
`--sign-key`. Code that escapes the sandbox onto a worker host could read
that key and sign false verdicts. To avoid that, workers can run with
`--sign-later`: they store the exact JSON of each result, and
`reprobot signer`, on a host that runs no reports, signs it (see Keeping
the key off the workers in SERVICE.md). A worker that was taken over can
still store false results while it is held, so give each deployment its
own key and make a new key (and publish the new public key) if a worker
host may have been reached. Without `--sign-key`, workers hold no secrets:
inputs go in, results come out.

## How we know it works

For a real bug, the same reproducer must give `REPRODUCED_AS_CLAIMED` on the
vulnerable commit and `NOT_REPRODUCED` on the fix commit. If the fix is
reverted, it must flip back. Every test fixture follows this rule, and so
does the real CVE evaluation in `eval/` (libxml2, jq, curl and PCRE2).

## Fix check

`reprobot run --fix COMMIT` runs the same report file twice: on the commit
in the report, then on COMMIT. Only the commit changes, so the reporter
files, the command and the reproducer hash stay the same. If the first run
does not reproduce (all runs crashed), the fix commit is not built, because
there is nothing to check. The verdict is `FIXED` (crashed, then no run
crashed), `NOT_FIXED` (still crashes in some or all runs, with the same or a
different crash) or `CANNOT_TELL` (the fix commit gave `BUILD_FAILED`,
`TIMEOUT`, `OOM` or `INVALID_INPUT`). A `FLAKY` report commit is
`CANNOT_TELL` too: a bug that crashes only sometimes cannot show that a fix
works.

In the service a report can carry a `fix_commit`. The worker runs both
commits in one job, under one lease, and stores the fix check next to the
result. If the fix run hits an infrastructure error the whole job is
retried; the report run is then a build cache hit. A signed fix check has
its own payload type (`application/vnd.reprobot.fix+json`), and the type is
part of what is signed, so a signed fix check can never pass as a signed
result or the other way round. It holds both runs, so it can be checked on
its own.

While the report runs on its own commit, the fix commit is built in the
background, so the fix run usually finds its build in the cache and the
check takes about one build instead of two. If the report does not
reproduce, that build is stopped. Machines with fewer than 4 CPUs build
nothing ahead, so the runs keep their CPUs.

## Bisect

`reprobot run --bisect GOOD` finds the first commit with the crash. It
runs the report on its own commit first; only a report that reproduced
there (every run crashed) is bisected. Then it walks the first-parent
history from the report commit back to GOOD. That is the main line of a
project that merges branches, so each commit in the list is the child of
the one before it. GOOD must be on it: a commit on a merged branch, a
later commit or an unrelated one gives `CANNOT_TELL` and runs nothing. A
merge that brings the bug in is named as the merge commit.

GOOD is run next, since the answer is only right if GOOD has no crash. If
it has the same crash, or gives no answer, the bisect stops with
`CANNOT_TELL`. Then it halves the range. Each commit is run like any
report, with the same files, command and number of runs, and gets a
verdict:

- **good**: `NOT_REPRODUCED`.
- **bad**: it crashed with the same bug as on the report commit: the same
  signature in any run, or the same crash line. A bisect looks for this
  bug, not for any crash; counting another crash as bad would name the
  commit that added the other bug. The crash line covers a rename of a
  function further up the stack.
- **skip**: anything else (`BUILD_FAILED`, `TIMEOUT`, `OOM`, another
  crash). The next commit tried is the untested one nearest the middle.

`FOUND` names the first bad commit and its parent, which is good. `RANGE`
means skips are left between the last good and the first bad commit, so it
is one of those. A bisect stops after 24 runs past GOOD (a long stretch of
commits that do not build) with `RANGE` too.

A bisect builds ahead. While one commit runs, the two commits the next step
may pick (one if this commit is good, one if it is bad) are built in the
background, so most steps find their build done and a bisect takes about
half the build time. At most three builds go at once, and a build whose
commit no step will pick any more is stopped. The verdict and the commits
that run are the same as without building ahead.

In the service a report can carry a `good_commit`. The bisect runs in the
same job as the report, and a signed bisect has its own payload type
(`application/vnd.reprobot.bisect+json`).

## Later

OSS-Fuzz project import, Firecracker.
Built since this list was first written: the Postgres job queue with
leases, the intake API with tokens and rate limits, the result page, signed
results, the fix check in the CLI (`run --fix`) and the service
(`fix_commit`), bisect (`run --bisect`, `good_commit`), the crash check from outside the process
(`reprobot-watch`), and the GitHub App intake for private vulnerability
reports (see SERVICE.md).
