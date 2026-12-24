# What is reprobot?

reprobot checks security reports by running them.

Open source projects get more security reports than they can read. Many of them describe bugs that do
not exist. You cannot see this from the text, because a well written fake looks like a real report.

reprobot does not judge the text. It builds the exact version of your code that the report names. Then
it runs the reporter's command and files in a sealed-off container, and tells you if the program really
crashed.

It works for projects written in C and C++.

## An example

A report about jq says: "Printing this number writes past the end of a buffer." The reporter sends the
input file and a small text file:

```yaml title="repro.yaml"
version: 1
project: jq
commit: c9a51565214eece8f1053089739aea73145bfd6b
profile: asan
run:
  cmd: ["bin/jq", ".", "poc/num.json"]
  repeat: 3
files: [num.json]
claim:
  sanitizer: address
  kind: heap-buffer-overflow
  frame: jvp_literal_number_literal
```

You run it:

```sh
reprobot run --project project.yaml repro.yaml
```

And you get an answer:

```text
state:     REPRODUCED_AS_CLAIMED
reason:    crashed in 3 of 3 runs, as claimed

crash:     address heap-buffer-overflow, WRITE of size 1
frames:
  #0 decToString src/decNumber/decNumber.c:3764
  #1 decNumberToString src/decNumber/decNumber.c:449
  #2 jvp_literal_number_literal src/jv.c:644
```

The report is right. This is a real bug in jq, CVE-2023-50246.

## What it can tell you

| Your question | The answer comes from |
|---|---|
| Does the program really crash? | [What each verdict means](verdicts.md) |
| Did somebody already report this crash? | [Is it a duplicate?](duplicates.md) |
| Does the fix work? | [Does the fix work?](check-a-fix.md) |
| Which commit added the bug? | [Which commit added the bug?](bisect.md) |

## Where to start

1. **[Check your first report](quickstart.md).** You check a real report about jq on your own computer.
   It takes a few minutes.
2. **Then pick the line that fits you:**

    | You are | Read this |
    |---|---|
    | A maintainer who gets reports | [Write the project file](project-file.md) |
    | A reporter who found a bug | [Write a repro.yaml](write-a-report.md) |
    | A team that wants to check many reports | [Set up the service](service.md) |

## What you need

You need **Linux on an Intel or AMD computer** (amd64), **Docker** and **git**.

reprobot can only check bugs that crash a program. It cannot check a wrong permission or a leaked
password. [What it cannot do](limits.md) has the full list.
