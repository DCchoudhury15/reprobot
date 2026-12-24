# Tested on real bugs

reprobot was tested on nine real bugs that are already fixed, in four projects.

## The test

Each report runs twice: on the last commit with the bug, and on the commit that fixed it. Only the commit changes. The
first run must crash as claimed, and the second must not crash.

| Project | Bug | Crash | With the bug | After the fix |
|---|---|---|---|---|
| libxml2 | CVE-2025-49794 | `heap-use-after-free` | crashed 3 of 3 | no crash |
| libxml2 | CVE-2025-49795 | `SEGV` | crashed 3 of 3 | no crash |
| libxml2 | CVE-2025-49796 | `SEGV` | crashed 3 of 3 | no crash |
| libxml2 | CVE-2025-24928 | `stack-buffer-overflow` | crashed 3 of 3 | no crash |
| libxml2 | CVE-2023-28484 | `SEGV` | crashed 3 of 3 | no crash |
| jq | CVE-2023-50246 | `heap-buffer-overflow` | crashed 3 of 3 | no crash |
| jq | CVE-2023-50268 | `stack-buffer-overflow` | crashed 3 of 3 | no crash |
| curl | CVE-2022-42915 | `double-free` | crashed 3 of 3 | no crash |
| PCRE2 | CVE-2026-86145 | `heap-buffer-overflow` | crashed 3 of 3 | no crash |

All nine came out right.

Eight of the nine inputs come from the projects themselves. They are the tests that the maintainers added with the
fix. The input for CVE-2025-24928 was written for this test.

## Nine wrong reports

There are also nine reports about bugs that do not exist. All of them gave `NOT_REPRODUCED`:

| Project | The report |
|---|---|
| libxml2 | A long but harmless text, with a claimed overflow in a real function |
| libxml2 | An overflow in a function that does not exist |
| libxml2 | An input file with the text of a crash in it, which the program prints |
| jq | A harmless number, with the claim of a real CVE |
| jq | An overflow in a function that does not exist |
| curl | A real CVE, but with a kind of address that never had the bug |
| curl | A host name that is too short to overflow anything |
| PCRE2 | A real CVE, but without the option that it needs |
| PCRE2 | An overflow in a function that does not exist |

In the three reports with an invented function, reprobot also said that the function is not in the code.

## How long it took

| What | Time |
|---|---|
| A full build | 18 to 39 seconds |
| A build that starts from an earlier one | mostly 1 to 5 seconds |
| A check when the build is there | under 1 second |
| All 27 checks, without `rebuild` | 464 seconds |
| All 27 checks, with [`rebuild`](faster-builds.md#add-a-rebuild-command) | 200 seconds |

These times are from one laptop with 12 CPUs. The code of the projects was already downloaded.

## What the tests showed

- **Two bugs can look the same.** CVE-2025-49795 and CVE-2025-49796 crash with the same functions, on different lines.
  That is why reprobot also compares the [crash line](duplicates.md).
- **The title of a CVE often names another function.** CVE-2025-49794 names a function that is not where the crash is. A
  report that copies it gets `REPRODUCED_DIFFERENT`.
- **The command matters as much as the input.** With `--noout`, `xmllint` does not reach three of the bugs.

## What this does not show

- Four projects and nine bugs are a small number. Each project is tested through one program.
- The wrong reports were written by hand for this test. They are not real reports that a project got.

## Run it yourself

You need Go, Docker, git and a network connection:

```sh
git clone https://github.com/DCchoudhury15/reprobot && cd reprobot
go test -tags eval -timeout 60m -v ./eval/
```

The reports, the inputs and the full results are in the folder [eval](../eval/README.md).
