# Write a repro.yaml

A `repro.yaml` is a small text file that tells reprobot how to see your bug. You send it together with your
input files.

## 1. Collect four things

- **The commit.** The exact version of the code that has the bug. Use the full commit id.
- **The command.** One command of one program that shows the bug.
- **The input files.** Make them as small as you can.
- **The crash.** What kind of crash it is, and in which function. Build the program with a
  [sanitizer](sanitizers.md) to see this.

Ask the maintainers for the project id and the name of the profile. Both are in their
[project file](project-file.md).

## 2. Write the file

Put your input files in a folder. Write `repro.yaml` next to them:

```yaml title="repro.yaml"
version: 1
project: jq
commit: c9a51565214eece8f1053089739aea73145bfd6b
profile: asan
run:
  cmd: ["bin/jq", ".", "poc/num.json"]
files:
  - num.json
claim:
  sanitizer: address
  kind: heap-buffer-overflow
  frame: jvp_literal_number_literal
  text: |
    Printing the number -10E-1000000001 overflows a heap buffer in
    jvp_literal_number_literal in jv.c.
```

| Part | How to fill it in |
|---|---|
| `project` | The project id. |
| `commit` | A commit id or a tag. Do not use a branch name, because a branch moves. Short forms like `HEAD~1` do not work. |
| `profile` | The name of the build, for example `asan`. |
| `run.cmd` | The command, as a list. The program is always `bin/` and its name. Your files are in `poc/`. |
| `files` | Your input files. A file that is not on this list is not there when the program runs. |
| `claim.sanitizer` | `address`, `undefined` or `memory`. |
| `claim.kind` | The kind of crash. See [What the kinds are called](sanitizers.md#what-the-kinds-are-called). |
| `claim.frame` | Optional. The function where it crashes. |
| `claim.text` | Optional. Your report in your own words. |

[repro.yaml fields](reference/repro-yaml.md) has every field with its limits.

## 3. Test it yourself

You can run the same check that the maintainers will run:

```sh
reprobot run --project project.yaml repro.yaml
```

You want to see `REPRODUCED_AS_CLAIMED`. If you see something else,
[What each verdict means](verdicts.md) tells you what to do.

## 4. Send it

Send `repro.yaml` and the files in the way the project asks for. If the project runs a reprobot service, you
can [send it over HTTP](send-a-report.md). If it takes reports on GitHub, you can
[put it into the report text](github-app.md#what-the-reporter-writes).

## Tips

- **Write the whole command.** One option can decide if the bug shows. With `--noout`, for example, the
  libxml2 tool `xmllint` skips the code where three of its bugs were.
- **Take the function from the crash, not from a CVE title.** The two are often different. reprobot looks
  for your function in the first 5 functions of the crash.
- **Leave `frame` out if you are not sure.** Then only the kind of crash is compared.
- **Name real functions and files in `text`.** reprobot looks them up in the code. A name that does not
  exist is shown to the maintainers.
- **You cannot use a shell.** `["sh", "-c", "..."]` is refused. Only programs that the maintainers listed can
  run.
- **Bugs that do not crash cannot be tested.** You can still describe one with `sanitizer: none`. The result
  is then `OUT_OF_SCOPE`, which means "not tested", not "wrong".

If the bug needs a network connection, read [Bugs that need a server](network-bugs.md).
