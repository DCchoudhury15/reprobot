# HTTP API

[Send a report over HTTP](../send-a-report.md) shows the normal way, step by step. This page lists everything.

## All addresses

| Request | What it does | Token |
|---|---|---|
| `POST /v1/reports` | Sends a report | yes |
| `GET /v1/reports/ID` | Shows a report as JSON | yes |
| `GET /reports/ID` | Shows a report as a page | yes |
| `GET /v1/reports/ID/signed` | The signed result | yes |
| `GET /v1/reports/ID/fix/signed` | The signed fix check | yes |
| `GET /v1/reports/ID/bisect/signed` | The signed search for the commit | yes |
| `GET /v1/signing-key` | The public key for signatures | no |
| `POST /v1/github/webhook` | Messages [from GitHub](../github-app.md) | no, they are signed |
| `GET /healthz` | `ok`, or 503 when the database does not answer | no |

Send the token in one of two ways:

- in the header `Authorization: Bearer TOKEN`, or
- as the password of a normal browser login. The user name can be anything.

## Send a report

`POST /v1/reports` takes a form (`multipart/form-data`) with these fields:

| Field | What it is | Rules |
|---|---|---|
| `repro` | The `repro.yaml` | Required, up to 1 MB |
| `file` | An input file. Repeat the field for more files. | Up to 100 files |
| `reporter` | A name to show with the report | Up to 256 bytes |
| `fix_commit` | Asks if [this commit fixes it](../check-a-fix.md) | A commit id or a tag |
| `good_commit` | Asks [which commit added it](../bisect.md) | A commit id or a tag |

A file name cannot have `/` or `\` in it, cannot start with a dot, and cannot be `repro.yaml`. The whole upload can have
60 MB.

The header `Idempotency-Key` is optional. It can have 255 bytes. The same key from the same token gives the first report
again.

| Status | Meaning |
|---|---|
| 202 | The report is in the queue |
| 200 | You already sent this key. This is the first report. |
| 400 | Something in the request is wrong |
| 401 | The token is missing or wrong |
| 413 | The upload is too large |
| 429 | Too many reports in an hour. See the header `Retry-After`. |
| 500 | A mistake on the server. The log of `serve` has more. |

The answer has `report_id`, `job_id` and `status_url`. An error looks like this:

```json
{
  "error": "missing repro field"
}
```

## Read a report

`GET /v1/reports/ID`. Add `?wait=SECONDS` to keep the request open until the check is done, for up to 50 seconds. If
results are signed, it also waits for the signature.

| Field | What it means |
|---|---|
| `report_id`, `job_id` | The ids |
| `project`, `reporter`, `created_at` | From the request |
| `repro_hash` | A code made from `repro.yaml` and its files. It is missing when `repro.yaml` has a mistake. |
| `state` | `queued`, `running`, `done` or `failed` |
| `attempts`, `max_attempts` | How often it was tried, and how often it can be tried |
| `last_error` | Why the last try did not work |
| `result` | The [result](result.md) |
| `duplicates` | Ids of reports with the same crash, up to 100 |
| `related` | Ids of reports with the same functions but another line, up to 100 |
| `signed` | `true` when there is a signed result |
| `sign_pending` | `true` while the result waits for `reprobot signer` |
| `fix` | The fix check, if you asked for one: `commit`, `state`, `reason`, `run` and `signed` |
| `bisect` | The search for the commit, if you asked for one: `good_commit`, `state`, `reason`, `first_bad`, `last_good`, `untested`, `commits`, `steps` and `signed` |

A report that you may not read gives the same answer as one that does not exist: 404.

## Messages from GitHub

`POST /v1/github/webhook` is only there when `serve` has `--github-webhook-secret`. Every message must have a valid
`X-Hub-Signature-256` header. If not, the answer is 401.

| `status` in the answer | Meaning |
|---|---|
| `queued` | The report will be checked |
| `duplicate` | This report is already there |
| `ignored` | There is nothing to do. `reason` says why, for example `the report has no reprobot block`. |
| `rejected` | The block has a mistake. `reason` says which. |
| `pong` | The answer to the test message that GitHub sends first |
