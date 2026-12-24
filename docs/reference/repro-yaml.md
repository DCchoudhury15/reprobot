# repro.yaml fields

The file that a reporter writes. [Write a repro.yaml](../write-a-report.md) shows how to do it step by step.

```yaml
version: 1
project: jq
commit: c9a51565214eece8f1053089739aea73145bfd6b
profile: asan
run:
  cmd: ["bin/jq", ".", "poc/num.json"]
  timeout_seconds: 30
  repeat: 5
files:
  - num.json
claim:
  sanitizer: address
  kind: heap-buffer-overflow
  frame: jvp_literal_number_literal
  text: |
    Printing the number overflows a heap buffer.
```

A field that is not in the tables below is an error, so a spelling mistake is found at once.

## The main fields

| Field | What it means | Rules |
|---|---|---|
| `version` | The version of this format | Always `1` |
| `project` | The project id | Required. Must be the `id` in the project file. |
| `commit` | The version of the code to test | Required. A commit id with 7 to 40 characters, or a tag. |
| `profile` | Which build to use | Required. A profile from the project file. |
| `files` | The input files, in the same folder as `repro.yaml` or below it | Up to 10 MB each and 50 MB together |

## run

| Field | What it means | Rules |
|---|---|---|
| `run.cmd` | The command, as a list | Required. Starts with `bin/` and a program from `outputs`. |
| `run.timeout_seconds` | How long one run may take | Default 30, at most 300 |
| `run.repeat` | How often to run it | Default 5, at most 20 |
| `run.servers` | [Servers](../network-bugs.md) that the program can talk to | Up to 4 |

The command starts in a folder with two folders in it: `bin/` has the programs, and `poc/` has the input files.

## run.servers

| Field | What it means | Rules |
|---|---|---|
| `port` | The port on `127.0.0.1` | 1 to 65535, each only once |
| `steps` | What the server does, from top to bottom | 1 to 64 steps |

Each step has exactly one of these:

| Step | What it does |
|---|---|
| `read` | Waits for data: `line`, `headers` or `any`. After 30 seconds without it, the connection is closed. |
| `send` | Sends a file from `files` |
| `sleep_ms` | Waits this many milliseconds, at most 10000 |
| `close` | With `true`, tells the program that no more data will come |

## claim

| Field | What it means | Rules |
|---|---|---|
| `claim.sanitizer` | Which sanitizer sees the bug | Required. `address`, `undefined`, `memory` or `none`. |
| `claim.kind` | The [kind of crash](../sanitizers.md#what-the-kinds-are-called) | Required, but not with `none` |
| `claim.frame` | The function where it crashes | Optional. Must be one of the first 5 functions of the project in the crash. |
| `claim.text` | The report in your own words | Optional. reprobot looks up to 50 function and file names from it in the code. |

With `none` nothing is run, and the verdict is `OUT_OF_SCOPE`.

??? note "Which names in `text` are looked up"

    - A word in backticks, like `` `parse_header` ``.
    - A word followed by `(`, like `parse_header(`.
    - A file name of a source file, like `src/parse.c` or `parse.c:120`. With a line number, reprobot also checks that
      the file has that many lines.

    Very common names like `memcpy` and `main` are left out.
