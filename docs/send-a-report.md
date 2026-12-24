# Send a report over HTTP

You need the address of the service, a [token](tokens.md), and a [repro.yaml](write-a-report.md) with its
files. The examples use `curl` and a service on your own computer.

## 1. Send it

```sh
curl -H "Authorization: Bearer $TOKEN" \
  -F repro=@repro.yaml -F file=@num.json \
  http://127.0.0.1:8080/v1/reports
```

Use one `-F file=@...` for each input file. The answer comes at once, with status 202:

```json
{
  "report_id": "d982c9f4-4a2f-4c84-9841-818349eb3488",
  "job_id": 1,
  "status_url": "/v1/reports/d982c9f4-4a2f-4c84-9841-818349eb3488"
}
```

## 2. Wait for the verdict

```sh
curl -H "Authorization: Bearer $TOKEN" \
  "http://127.0.0.1:8080/v1/reports/$ID?wait=50"
```

`wait=50` keeps the request open until the check is done, for up to 50 seconds. You do not have to ask again and
again. If the check needs more time, you get the report as it is now. Then send the same request once more.

This is a shortened answer:

```json
{
  "report_id": "d982c9f4-4a2f-4c84-9841-818349eb3488",
  "project": "jq",
  "state": "done",
  "result": {
    "state": "REPRODUCED_AS_CLAIMED",
    "reason": "crashed in 3 of 3 runs, as claimed"
  },
  "duplicates": [],
  "related": []
}
```

There are two fields called `state`:

- The outer one is about the work: `queued`, `running`, `done` or `failed`.
- The one in `result` is the [verdict](verdicts.md).

`failed` means that reprobot could not do the check. It is not a verdict. The field `last_error` says why.

## 3. Look at it in a browser

`http://127.0.0.1:8080/reports/ID` shows the same report as a page. When the browser asks for a password, type
the token. The user name can be anything.

## Ask for more

Add one of these fields when you send the report:

| Field | What it asks for |
|---|---|
| `-F fix_commit=71c2ab5` | [Does this fix work?](check-a-fix.md) The answer is in the field `fix`. |
| `-F good_commit=jq-1.6` | [Which commit added the bug?](bisect.md) The answer is in the field `bisect`. |
| `-F reporter=alice` | A name to show with the report. |

## Send it again safely

If the connection breaks, you may not know if the report arrived. Give every report a key that you make up:

```sh
curl -H "Authorization: Bearer $TOKEN" -H "Idempotency-Key: report-42" \
  -F repro=@repro.yaml -F file=@num.json \
  http://127.0.0.1:8080/v1/reports
```

When you send the same key again, you get the first report back, with status 200. No second report is made, and
it does not count for your hourly limit.

## When it is refused

| Status | Meaning |
|---|---|
| 400 | Something is wrong with the request. The text says what, for example `missing repro field`. |
| 401 | The token is missing or wrong. |
| 404 | There is no such report, or your token may not read it. |
| 413 | The upload is larger than 60 MB. |
| 429 | Too many reports in one hour. Wait as long as the header `Retry-After` says. |

The server only checks that the project exists. A mistake in the rest of `repro.yaml` gives the verdict
`INVALID_INPUT` later.

[HTTP API](reference/api.md) lists every request and field.
