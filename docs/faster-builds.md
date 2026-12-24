# Make builds faster

The build is the slow part of a check. reprobot saves time in two ways: it keeps every build, and it can
start a new build from an earlier one.

## Builds are kept

reprobot builds a commit once. Every later check of that commit uses the same build. For jq, the first
check took 63 seconds and the second took half a second.

A build is used again only when all of these are the same: the project id, the commit, the profile and the
image. If you change the build command, reprobot builds again.

## Add a rebuild command

When a check needs another commit, most of the source files are still the same. With `rebuild`, reprobot
starts from the folder of an earlier build and changes only the files that differ. Your build tool then
compiles only those:

```yaml
profiles:
  asan:
    build: >-
      autoreconf -fi
      && ./configure --disable-shared CFLAGS="-fsanitize=address -g -O1"
      && make -j2
    rebuild: make -j2
```

`rebuild` is usually the last part of `build`. For jq, a full build took 49 seconds. The build of the fix
commit, made this way, took 1 second.

This helps most when you [check a fix](check-a-fix.md) or
[look for the commit that added a bug](bisect.md).

!!! warning "Use it only if your build tool sees every change"

    `rebuild` must give the same program as `build`. If your Makefile does not notice a changed header file,
    leave `rebuild` out.

??? note "What reprobot does to keep this safe"

    - If `rebuild` fails, reprobot builds the commit again from an empty folder with `build`. Only that
      result counts.
    - It starts from the kept build that has the fewest changed files. It keeps up to 3 for each profile and
      image.
    - If more than 500 files changed, it does a full build.
    - The result shows which commit it started from, in the line `build: rebuilt from c9a5156`.

## Runs go at the same time

reprobot runs the program 5 times by default. It starts as many of these runs together as fit in the CPUs
and memory of the computer. To choose the number yourself:

```sh
reprobot run --parallel 2 --project project.yaml repro.yaml
```

`--parallel 1` does one run after the other.

## It does not overload the computer

Every build and every run has a CPU and a memory limit, from `limits` in the project file. Before a
container starts, reprobot waits until its limits fit into what is free.

It counts all CPUs of the computer, and all its memory minus one tenth. At least 1 GB always stays free.

One `reprobot` program counts only its own containers. If you start several at once, they do not know about
each other. For many reports, use [the service](service/index.md) with one worker.

## Clean up old builds

Builds stay until you remove them. This command removes the ones that no check used for 30 days:

```sh
reprobot cache prune
```

Add `--dry-run` to see first what it would remove. Add `--unused-for 7d` to pick another age. The downloaded
code stays.
