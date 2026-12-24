# What each verdict means

Every check ends with one verdict. It is in the line `state`.

| Verdict | What happened |
|---|---|
| `REPRODUCED_AS_CLAIMED` | Every run crashed, and the crash is the one in the report. |
| `REPRODUCED_DIFFERENT` | Every run crashed, but not in the way the report says. |
| `NOT_REPRODUCED` | No run crashed. |
| `FLAKY` | Some runs crashed and some did not. |
| `TIMEOUT` | No run crashed, and at least one took too long. |
| `OOM` | No run crashed, and at least one used too much memory. |
| `BUILD_FAILED` | The code did not build at that commit. |
| `INVALID_INPUT` | Something in one of the two files is wrong. |
| `OUT_OF_SCOPE` | The report is not about a crash, so it was not tested. |

## The bug is real

### REPRODUCED_AS_CLAIMED

The kind of crash is the one in the report. If the report names a function, that function is one of the first
5 in the crash. This is a real bug. Fix it, and then [check the fix](check-a-fix.md).

### REPRODUCED_DIFFERENT

This is also a real crash, so do not close the report. The result says what is different:

```text
state:     REPRODUCED_DIFFERENT
reason:    crashed in 3 of 3 runs, but not as claimed

claim findings:
  - claimed kind "stack-buffer-overflow" but saw "heap-buffer-overflow"
```

Often the reporter only used another name. Sometimes the report found a second bug.

### FLAKY

The crash is real, but it does not happen every time. The reason says how often, for example
`crashed in 2 of 5 runs`. Bugs that depend on timing or on memory that was never filled in can look like
this. Ask for a higher `repeat`, up to 20, to see how often it happens.

## The bug did not show

### NOT_REPRODUCED

The program ran and did not crash. Most wrong reports end here. But a real bug can end here too, when the
command, the commit or an input file is not the right one.

Look for `claim findings`:

```text
claim findings:
  - function "jvp_number_scientific_print" does not appear anywhere in the code at c9a5156
```

A report about code that does not exist is very likely wrong. If all names are right, ask the reporter for
the full crash output and the full command.

### TIMEOUT and OOM

The program did not finish in time, or it used up its memory. **This can be a real bug**, for example a loop
that never ends. reprobot never calls it fake.

Run it with a longer `timeout_seconds` (up to 300), or raise `memory_mb` in the project file. Then you see if
it is only slow.

## The report was not tested

### BUILD_FAILED

The result shows the end of the build log. If other commits build, this commit is broken or needs other
options. If no commit builds, look at [When the build fails](project-file.md#when-the-build-fails).

### INVALID_INPUT

The reason says which field is wrong:

| Reason | What to do |
|---|---|
| `commit "..." does not exist in the project repo` | Ask the reporter for the right commit. |
| `run.cmd[0] must be a program the project builds (bin/jq), got "sh"` | The command must start with a program from `outputs`. |
| `project "jq" has no profile "msan" (known: asan)` | Pick a profile that exists. |
| `field repeats not found` | A field name is spelled wrong. |

### OUT_OF_SCOPE

The report says `sanitizer: none`. It is about something that is not a crash, like a missing check for a
password. A person has to look at it.

## Use the verdict in a script

The exit code of `reprobot run` tells you the result:

| Exit code | Meaning |
|---|---|
| 0 | `REPRODUCED_AS_CLAIMED`. With `--fix` it means `FIXED`, and with `--bisect` it means `FOUND`. |
| 1 | Any other verdict. |
| 2 | The command line is wrong. |
| 3 | reprobot could not do its work, for example because Docker is not running. This is not a verdict. |

Add `--json` to get everything as JSON. [Result fields](reference/result.md) explains it.
