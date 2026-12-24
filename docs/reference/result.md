# Result fields

`reprobot run --json` prints this. The service has the same fields in `result`.

```json
{
  "state": "REPRODUCED_AS_CLAIMED",
  "reason": "crashed in 3 of 3 runs, as claimed",
  "inputs": {
    "project": "jq",
    "commit": "c9a51565214eece8f1053089739aea73145bfd6b",
    "profile": "asan",
    "image_digest": "sha256:b803fd6fd7ebde53965c3e9bd9ce5403932e9fca382467b190c2bb41528eb3d8",
    "reproducer_hash": "4b255ea5928ab4845944878ef3eaaf41970cb2f964beca468183d25448a3464e",
    "build_cache_key": "43d5b3baf72689112270d75d242cbd91a71f0fabbdd34062f4d6b2059cc744b7",
    "sandbox_runtime": "runc"
  },
  "crashed": 3,
  "build_cache_hit": true
}
```

This example is shortened. It leaves out `runs`, `crash` and the times.

## The main fields

| Field | What it means |
|---|---|
| `state` | The [verdict](../verdicts.md) |
| `reason` | One sentence that explains it |
| `inputs` | What exactly was tested |
| `runs` | One entry for each run |
| `crashed` | How many runs crashed |
| `crash` | The crash. If runs crashed in different ways, the most common one. |
| `claim_findings` | What in the report does not fit the code or the crash |
| `build_cache_hit` | `true` if the build was already there |
| `build_rebuilt_from` | The commit that the build started from, with [`rebuild`](../faster-builds.md) |
| `build_log_tail` | The end of the build log, when the build failed |
| `started_at`, `finished_at` | The times |
| `report_id` | The id of the report. Only in the service. |

## inputs

| Field | What it means |
|---|---|
| `project`, `profile` | From the two files |
| `commit` | The full commit id |
| `image_digest` | The exact image |
| `reproducer_hash` | A code made from `repro.yaml` and all its files |
| `build_cache_key` | The name of the build in the cache |
| `sandbox_runtime` | `runc`, or `runsc` with gVisor |

## runs

| Field | What it means |
|---|---|
| `exit_code` | How the program ended |
| `timed_out` | `true` if it took too long |
| `oom_killed` | `true` if it used too much memory |
| `duration_ns` | How long it ran, in billionths of a second |
| `crash` | The crash of this run |
| `report` | The report of the sanitizer |
| `stderr_tail` | The end of what the program printed to stderr |
| `note` | Why a sanitizer report was not counted, if that happened |

## crash

| Field | What it means |
|---|---|
| `sanitizer` | `address`, `undefined` or `memory` |
| `kind` | The [kind of crash](../sanitizers.md#what-the-kinds-are-called) |
| `access`, `size` | `READ` or `WRITE`, and how many bytes, if the sanitizer says it |
| `frames` | The functions that were running. Each has `index`, `function`, `file`, `line` and `module`. |
| `signature`, `signature_text` | The [signature](../duplicates.md) and the text it was made from |
| `site`, `site_text` | The [crash line](../duplicates.md) and the text it was made from |

## With --fix

| Field | What it means |
|---|---|
| `fix` | `FIXED`, `NOT_FIXED` or `CANNOT_TELL` |
| `reason` | One sentence that explains it |
| `fix_commit` | The commit as you wrote it |
| `report` | The full result on the commit of the report |
| `fix_run` | The full result on the fix. It is missing when the report did not crash on its own commit. |

## With --bisect

| Field | What it means |
|---|---|
| `bisect` | `FOUND`, `RANGE` or `CANNOT_TELL` |
| `reason` | One sentence that explains it |
| `good_commit` | The good commit as you wrote it |
| `first_bad`, `last_good` | The two commits around the change |
| `untested` | With `RANGE`: how many commits are between them |
| `commits` | How many commits were searched |
| `report` | The full result on the commit of the report |
| `steps` | Every commit that ran. Each has `commit`, `verdict`, `state`, `reason` and `signature`. |

With `--fix` and `--bisect` in the service, every result also has `report_id`.
