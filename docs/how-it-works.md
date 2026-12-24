# How it works

reprobot takes two files. One comes from the reporter and one from the maintainers. It builds the code,
runs it, and looks at how the program ended.

```mermaid
flowchart LR
  A[Report] --> B[Check the names]
  B --> C[Build that commit]
  C --> D[Run it several times]
  D --> E[Verdict]
```

## The two files

| | `repro.yaml` | `project.yaml` |
|---|---|---|
| Written by | the reporter | the maintainers |
| How often | once for each report | once for the project |
| Says | which commit, which command, which input files, and what crash to expect | where the code is, how to build it, and which programs may run |

The reporter picks a build by its name. The reporter cannot change how the code is built, and cannot run
a program that the maintainers did not list.

## What happens to a report

1. **reprobot reads both files.** If something is wrong in them, it stops and says what.
2. **It checks the names in the report.** If the report names a function or a file, reprobot looks for it
   in the code at that commit. A name that does not exist is added to the result. This alone never
   decides the verdict.
3. **It builds the commit.** The build uses a *sanitizer*. This is a part of the compiler that adds
   checks to the program. When the program uses memory in a wrong way, the sanitizer stops it and writes
   a report.
4. **It runs the command several times.** The default is 5 runs. Every run gets a new container with no
   network, and with limits on time, memory and CPU.
5. **It decides if there was a real crash.** Text on the screen does not count, because the reporter
   controls the input and could make the program print anything.
   [Why a report cannot fake a crash](fake-crashes.md) explains what counts.
6. **It compares the crash with the report.** Is it the same kind of crash, in the function that the
   report names?
7. **It gives a verdict.** [What each verdict means](verdicts.md) lists all of them.

These are fixed rules. No AI model takes part in the decision.

## What takes time

Building takes most of the time. In the test with jq, the build took 49 seconds and the 3 runs took half
a second.

So reprobot keeps every build. A second report about the same commit does not build again. It can also
build a new commit from the files of an earlier one, so only the changed files are compiled. See
[Make builds faster](faster-builds.md).

## One computer or a service

There are two ways to use reprobot:

- **`reprobot run`** checks one report on your computer. You need nothing else.
- **`reprobot serve`** and **`reprobot worker`** take reports over HTTP, keep them in a database and check
  them in the background. See [Set up the service](service/index.md).

Both check a report in the same way.

??? note "Read more about the inside"

    The [design document](DESIGN.md) is for people who work on reprobot itself. It explains each step in
    detail and why it was built that way.
