# What it cannot do

reprobot answers one question: does this input crash this program at this commit? This page lists what is outside of
that.

## Bugs it cannot test

| Bug | Why not |
|---|---|
| A wrong permission, a missing password check, a leaked secret | Nothing crashes. The verdict is `OUT_OF_SCOPE`. |
| A wrong result | Nothing crashes. |
| A memory leak | It is not counted as a crash. |
| A bug that needs the internet | A run has no network. A small [server](network-bugs.md) can stand in for simple cases. |
| A bug that needs several commands | A report has one command of one program. |
| A bug in a library without a program | There must be a program that uses the library, for example its own test program. |
| A bug on another system, like Windows, macOS or ARM | Runs happen on Linux on amd64. |

A bug that cannot be tested is not a wrong report. Somebody has to read it.

## What a verdict does not say

- **`NOT_REPRODUCED` is not proof that there is no bug.** It says that this command with this input did not crash at
  this commit.
- **`REPRODUCED_AS_CLAIMED` does not say how dangerous the bug is.** It says that the crash is real. If an attacker can
  use it is another question.
- **`FIXED` is about this one input.** Another input may still find the same bug.
- **`TIMEOUT` and `OOM` are open questions.** They can be a real bug or only a slow program.

## Programs you should not test

Do not list a program that can run machine code from its input. It could make a crash that looks real. See
[What this does not cover](fake-crashes.md#what-this-does-not-cover).

## What is missing today

| What | More |
|---|---|
| Projects from OSS-Fuzz | You cannot import their build settings. You write your own project file, or let `reprobot init` do it. |
| Git submodules | reprobot downloads only the repository itself. |
| Builds that need the network | Everything has to be in the image or in the repository. |
| gVisor | reprobot uses it if it is there, but this is not tested. |
| The GitHub App | It has not run with GitHub itself yet. |
| Deleting reports | The service keeps every report. |

reprobot is a young project. The first version came out in December 2026.
