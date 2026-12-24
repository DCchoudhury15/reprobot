# Check your first report

You check a real report about jq, a program that reads JSON. Then you check the fix, and then a report
that is wrong.

You need Linux on amd64, Docker and git.

## 1. Get reprobot

This downloads the examples and the latest release:

```sh
git clone https://github.com/DCchoudhury15/reprobot && cd reprobot
curl -fsSL https://github.com/DCchoudhury15/reprobot/releases/latest/download/reprobot_linux_amd64.tar.gz | tar -xz reprobot
```

## 2. Check a real report

```sh
./reprobot run --project eval/jq/project.yaml eval/jq/cve-2023-50246/repro.yaml
```

The first check is slow, because reprobot has to download a compiler image (gcc) and jq, and then build
jq. After the download it took about one minute on a laptop.

You see this:

```text
building profile asan at c9a5156
build of c9a5156 finished in 49s
state:     REPRODUCED_AS_CLAIMED
reason:    crashed in 3 of 3 runs, as claimed

crash:     address heap-buffer-overflow, WRITE of size 1
frames:
  #0 decToString src/decNumber/decNumber.c:3764
  #1 decNumberToString src/decNumber/decNumber.c:449
  #2 jvp_literal_number_literal src/jv.c:644
signature: 37277a99860961d5
           heap-buffer-overflow|decToString|decNumberToString|jvp_literal_number_literal

commit:    c9a5156
image:     sha256:b803fd6fd7ebde53965c3e9bd9ce5403932e9fca382467b190c2bb41528eb3d8
runtime:   runc
cache hit: no
duration:  1m3.1s
```

Run the same command again. Now it takes about half a second, because the build is kept.

## 3. Read the answer

| Line | What it says |
|---|---|
| `state` | The verdict. Here: it crashed, and it crashed the way the report says. |
| `reason` | How many runs crashed. The report asked for 3 runs. |
| `crash` | What went wrong: the program wrote 1 byte outside of its heap memory. |
| `frames` | The functions that were running. The first one is where it crashed. |
| `signature` | A short name for this crash. Two reports with the same signature are usually the same bug. |
| `commit` | The version of jq that was tested. |
| `image` | The exact compiler image that was used. |
| `runtime` | The program that ran the container. `runc` is Docker's normal one. |
| `cache hit` | `yes` when the build was already there. |

## 4. Check the fix

jq fixed this bug in commit `71c2ab5`. Add `--fix` to run the same report on that commit too:

```sh
./reprobot run --project eval/jq/project.yaml --fix 71c2ab5 eval/jq/cve-2023-50246/repro.yaml
```

The last two lines are the answer:

```text
fix:       FIXED
reason:    crashed on c9a5156, no crash on 71c2ab5
```

## 5. Check a report that is wrong

This report names a function that does not exist in jq:

```sh
./reprobot run --project eval/jq/project.yaml eval/jq/false-made-up-function/repro.yaml
```

```text
state:     NOT_REPRODUCED
reason:    no crash in 3 runs

claim findings:
  - function "jvp_number_scientific_print" does not appear anywhere in the code at c9a5156
```

There was no crash. reprobot also noticed that the function is not in the code.

## 6. Clean up

reprobot keeps its downloads and builds in `~/.cache/reprobot`. To remove them:

```sh
rm -rf ~/.cache/reprobot
```

The compiler image stays in Docker. Remove it with `docker image rm gcc:15` if nothing else uses it.

## What to do next

- [How it works](how-it-works.md) explains what just happened.
- [Write the project file](project-file.md) sets up reprobot for your own code.
