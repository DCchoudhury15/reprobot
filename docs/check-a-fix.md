# Does the fix work?

You have a report that crashes, and a commit that should fix it. reprobot can run the same report on both.

```sh
reprobot run --project project.yaml --fix 71c2ab5 repro.yaml
```

`--fix` takes a commit id or a tag. The commit must be in the repository of the project.

You see both results and then the answer:

```text
== on the report commit ==
state:     REPRODUCED_AS_CLAIMED
reason:    crashed in 3 of 3 runs, as claimed
...

== on the fix commit ==
state:     NOT_REPRODUCED
reason:    no crash in 3 runs
...

fix:       FIXED
reason:    crashed on c9a5156, no crash on 71c2ab5
```

## The three answers

| Answer | What it means |
|---|---|
| `FIXED` | It crashed on the old commit, and no run crashed on the fix. |
| `NOT_FIXED` | It still crashes on the fix, in at least one run. |
| `CANNOT_TELL` | One of the two sides gave no clear answer. |

You get `CANNOT_TELL` when:

- the report does not crash on its own commit, so there is nothing to compare,
- the crash comes only sometimes (`FLAKY`), or
- the fix commit does not build, takes too long or uses too much memory.

`NOT_FIXED` also says if it is the same crash or another one. Another crash can mean that the fix only moved
the problem.

## How long it takes

reprobot builds the fix while the report still runs, so you wait for about one build and not for two. This
needs a computer with 4 CPUs or more. A [`rebuild` command](faster-builds.md#add-a-rebuild-command) makes it
even faster.

## In a script

The exit code is 0 only for `FIXED`. So you can use the report as a test for your fix.

`FIXED` means that this one input does not crash any more. It does not prove that the bug is gone for every
input.

## In the service

Send the field `fix_commit` with the report. See [Send a report over HTTP](send-a-report.md#ask-for-more).
