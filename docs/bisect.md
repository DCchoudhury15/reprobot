# Which commit added the bug?

You know that the bug is there now. You know an older version without it. reprobot can find the commit in
between that added it.

```sh
reprobot run --project project.yaml --bisect jq-1.6 repro.yaml
```

`--bisect` takes the good commit: an older commit id or tag where the bug is not there yet.

This is the real output for a bug in jq:

```text
== bisect ==
  2e01ff1fb696  good  NOT_REPRODUCED         no crash
  371abc73ba97  good  NOT_REPRODUCED         no crash
  4af3f99728f9  good  NOT_REPRODUCED         no crash
  fb493df0188e  bad   REPRODUCED_AS_CLAIMED  the same crash
  5a52553a3be6  bad   REPRODUCED_AS_CLAIMED  the same crash
  680baeffeb79  bad   REPRODUCED_AS_CLAIMED  the same crash
  4d4c17ca6a9e  good  NOT_REPRODUCED         no crash
  29698118c51d  good  NOT_REPRODUCED         no crash
  044b38595cc2  good  NOT_REPRODUCED         no crash
  27a4d5757e42  good  NOT_REPRODUCED         no crash

bisect:    FOUND
reason:    the crash first appears in 680baef; its parent 27a4d57 has no crash
first bad: 680baeffeb7983e7570b5e68db07fe47f94db8c7
last good: 27a4d5757e42d9653585eeddda78e8d313bad194
```

Commit `680baef` added the bug.

## How it searches

1. It runs the report on its own commit. If it does not crash there, it stops.
2. It runs the report on the good commit. If it crashes there too, it stops and asks for an older one.
3. It takes the commit in the middle and runs the report there. If it crashes, the bug is older. If not, the
   bug is newer. It repeats this until two neighbours are left: one good and one bad.

Each step cuts the search in half. There were 464 commits between `jq-1.6` and the report. The search needed only 10 steps.

Each commit gets one of three marks:

| Mark | Meaning |
|---|---|
| `good` | No crash. |
| `bad` | The same crash as in the report: the same [signature or crash line](duplicates.md). |
| `skip` | This commit cannot tell. It did not build, took too long, or crashed in another way. |

## The three answers

| Answer | What it means |
|---|---|
| `FOUND` | `first bad` is the commit that added the bug. |
| `RANGE` | Some commits had to be skipped. The bug came in after `last good`, and `first bad` already has it. |
| `CANNOT_TELL` | The search could not start. The reason says why. |

The exit code is 0 only for `FOUND`.

## Rules

- **The good commit must be on the main line.** reprobot follows the first parent of each commit. A commit from
  a branch that was merged later gives `CANNOT_TELL`.
- **If a merge brought the bug in, the merge commit is named.** reprobot does not look inside the merged
  branch.
- **It stops after 24 commits.** That is enough for millions of commits. It only happens when very many commits
  do not build. You then get `RANGE`.

## How long it takes

Most of the time goes into builds. reprobot builds the next two commits it could need while it still tests the
current one. A [`rebuild` command](faster-builds.md#add-a-rebuild-command) helps a lot here. The 10 steps above
took 2 to 4 minutes on a laptop.

## In the service

Send the field `good_commit` with the report. See [Send a report over HTTP](send-a-report.md#ask-for-more).
