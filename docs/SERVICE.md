# reprobot service

`reprobot serve` runs the intake API and the result pages. `reprobot worker`
takes queued reports and checks them with the runner. Both use one Postgres
database and the same data directory.

## Tokens

Reports describe bugs that are not public yet, so the API should not be
open. Make a token per person or system:

```sh
reprobot token alice >> /etc/reprobot/tokens
```

The token is printed once, on stderr. The file line, on stdout, is the name
and the sha256 of the token, so the tokens file holds no secrets. Start
`serve` with `--tokens /etc/reprobot/tokens`. Then every route except
`/healthz` needs a token:

- `Authorization: Bearer TOKEN`, or
- Basic auth with the token as the password (any user name), so a browser
  can open the result pages.

A missing or wrong token gets `401`, before the upload is read. To remove a
token, delete its line and restart `serve`.

Any token can submit a report for any project. Who can read a report
depends on the token:

- A reporter token (a plain `NAME SHA256` line) reads only the reports it
  submitted.
- A maintainer token has a third field, the projects whose reports it
  reads: `NAME SHA256 curl,libxml2`, or `NAME SHA256 *` for every project.
  Add it by hand after `reprobot token` prints the line.

A report the token may not read gets `404`, the same as an id that does not
exist. The duplicate and related lists on a report only show reports the
token may read, so a reporter does not learn that someone else sent the
same crash. An `Idempotency-Key` is unique per token: two reporters who
pick the same key get two reports. Reports sent while the server ran
without tokens have no owner, so only maintainer tokens read them.

Each report costs a build and three sandboxed runs, so a token may send
at most `--reports-per-hour` reports (default 20, `0` turns it off) in any
hour. Over that, `POST /v1/reports` gets `429` with a `Retry-After` header
in seconds. A request without an `Idempotency-Key` is refused before its
upload is read; repeating an earlier request with the same key returns the
earlier report and does not count. The count lives in the database, so it
holds across restarts and several `serve` processes. Without `--tokens`
there is no limit.

Without `--tokens` the API is open;
`serve` then refuses a non-loopback `--addr` unless `--insecure-no-auth` is
given, for use behind a reverse proxy that authenticates users. Serve over
TLS (for example behind that proxy) so tokens are not sent in clear text.

## Running

```sh
reprobot serve \
  --db postgres://reprobot@localhost/reprobot \
  --data /var/lib/reprobot \
  --projects /etc/reprobot/projects \
  --tokens /etc/reprobot/tokens \
  --sign-pub /etc/reprobot/signing.pub \
  --addr 127.0.0.1:8080

reprobot worker \
  --db postgres://reprobot@localhost/reprobot \
  --data /var/lib/reprobot \
  --projects /etc/reprobot/projects \
  --cache /var/cache/reprobot \
  --lease 5m \
  --sign-key /etc/reprobot/signing.key
```

- `--projects` holds one `<project>.yaml` per project. The file name is the
  project id: lowercase letters, digits, `.`, `_` and `-`, at most 64
  characters.
- `--cache` defaults to `DATA/cache`. Temp files that a killed worker
  leaves there are removed by the next run once they are a day old. Builds
  stay until you prune them: `reprobot cache prune --cache DIR` removes the
  ones no check has used for 30 days (`--unused-for`, `--dry-run`), for
  example from a daily cron job.
- All builds and runs of a worker share one budget of CPUs and memory:
  the Docker host's CPUs and its memory less a tenth, at least 1 GB. Each
  container waits until its limits fit, so a busy worker never asks the
  machine for more than it has (see the design doc). `--cpus` and
  `--memory-mb` set the budget by hand, for example to leave room for
  other services on the machine.
- `--concurrency` jobs run at the same time. The default, 0, takes as many
  jobs as there are default-size containers (2 CPUs, 2048 MB) in the
  budget, at least 2: 6 on a 12-CPU laptop, 32 on a 64-CPU machine with
  plenty of memory. Each job runs its proof of concept several times at
  once (`--parallel`), as many as the budget allows.
- A new report starts within milliseconds: the server announces each new
  job with a Postgres notification, and each worker keeps one connection
  listening for it. Retries after a failure and jobs whose worker died are
  found by polling (`--poll`, 1 second). A connection pooler in
  transaction mode (PgBouncer) does not pass notifications on; point
  `serve` and the workers straight at Postgres, or they fall back to
  polling and say so in the log.
- Each worker has one loop that claims jobs, and it claims only while a
  job slot is free. So an idle worker asks the database once per poll
  however many slots it has, and a new job wakes one claim per worker, not
  one per slot. On a test with 4 idle workers of 16 slots each, a burst of
  200 reports took 3 claims per report instead of 34, and an idle worker
  held 2 database connections instead of 13.
- Both commands apply the database migrations at start. An advisory lock
  makes it safe to start several processes at once.
- Workers read reports from the paths the server stored, so `serve` and all
  workers must see the data directory at the same path.
- Stop with SIGINT or SIGTERM. `serve` finishes open requests (at most 30
  seconds); a request that waits for a verdict gets the report as it is
  at once. `worker` cancels the jobs it is running and puts them back in
  the queue.

## API

`POST /v1/reports` takes `multipart/form-data`:

| Field | |
|---|---|
| `repro` | the `repro.yaml` (required) |
| `file` | a reporter file, zero or more; stored next to `repro.yaml` under its own name |
| `reporter` | optional name, at most 256 bytes |
| `fix_commit` | optional commit hash or tag that claims to fix the bug; asks for a fix check (see below) |
| `good_commit` | optional commit hash or tag on the main line that does not have the bug; asks for a bisect (see below) |

- Header `Idempotency-Key` is optional. Sending the same key again returns
  `200` with the ids of the first report and stores nothing.
- The body limit is 60 MB; a larger body gets `413`.
- File names must not be empty, contain `/` or `\`, start with `.`, or be
  `repro.yaml`.
- Only the `project` field of `repro.yaml` is checked here: it must name a
  file in `--projects`. The worker validates the rest.
- `fix_commit` and `good_commit` must be a commit hash or a tag name, the same rule as
  `commit` in `repro.yaml`. Anything else (`HEAD~1`, `a..b`, a flag) gets
  `400`.
- Success is `202` with `{"report_id", "job_id", "status_url"}`. Errors are
  `{"error": "..."}` with status `400`, `401`, `413`, `429` or `500`.

```sh
curl -H "Authorization: Bearer $REPROBOT_TOKEN" \
  -H 'Idempotency-Key: report-42' \
  -F repro=@repro.yaml -F file=@input.bin -F reporter=alice \
  http://127.0.0.1:8080/v1/reports
```

`GET /v1/reports/{id}` returns the report, its job state, attempts,
`last_error`, the result once there is one, and `duplicates`: ids of other
reports in the same project with the same crash signature and crash line,
and `related`: ids with the same signature that crash on a different line
(see Dedup in DESIGN.md). Each list holds at most 100 ids. Unknown or
malformed ids give `404`. `repro_hash` is the same value the result later
shows as `inputs.reproducer_hash`: a hash of `repro.yaml` and the files it
lists. Uploaded files it does not list are not mounted and not hashed. It is
missing when `repro.yaml` is not valid; the result then says why.

With a `fix_commit` the report also has `fix`: `commit` as sent, then,
once the job is done, `state` (`FIXED`, `NOT_FIXED` or `CANNOT_TELL`),
`reason`, `run` (the full result on the fix commit; absent when the report
did not reproduce, because then the fix commit is not built) and `signed`.
The verdicts are the same as `reprobot run --fix` (see Fix check in
DESIGN.md).

With a `good_commit` the report also has `bisect`: `good_commit` as sent,
then, once the job is done, `state` (`FOUND`, `RANGE` or `CANNOT_TELL`),
`reason`, `first_bad` and `last_good` (for `FOUND` and `RANGE`),
`untested` (for `RANGE`: commits between them that gave no answer),
`commits` (how many commits were in range), `steps` (each commit run: its
`verdict` good, bad or skip, `state` and `reason`) and `signed`. The
verdicts are the same as `reprobot run --bisect` (see Bisect in DESIGN.md).

Add `?wait=SECONDS` (at most 50) to wait for the verdict instead of
polling: the answer comes as soon as the job is done or failed for good,
or when the time is up, whichever is first. It is the same JSON either
way; look at `state`. `serve` hears finished jobs from a Postgres
notification, so the answer comes within milliseconds of the result. A
report the token may not read is a `404` at once, as without `wait`.

```sh
curl -H "Authorization: Bearer $REPROBOT_TOKEN" \
  "http://127.0.0.1:8080/v1/reports/$ID?wait=50"
```

`GET /reports/{id}` is the same as an HTML page, with no JavaScript.

`GET /v1/reports/{id}/signed` returns the signed result (see Signed results
below), with the same access rules as the report. It is `404` when the
report has no signed result. The report JSON has `"signed": true` when it
has one, and `"sign_pending": true` while the result waits for
`reprobot signer` (see Keeping the key off the workers below). A request
with `?wait=` waits for the signature too.

`GET /v1/reports/{id}/fix/signed` returns the signed fix check, with the
same rules. It is `404` when the report has no signed fix check.
`GET /v1/reports/{id}/bisect/signed` does the same for the bisect.

`GET /v1/signing-key` returns the public key from `--sign-pub` as PEM. It
needs no token, and is `404` when no key is set.

`GET /healthz` returns `ok`, or `503` when the database does not answer.

## Signed results

Make a key with `reprobot keygen /etc/reprobot` and start every worker with
`--sign-key /etc/reprobot/signing.key`. Each result is then signed when its
job finishes, with the report id set in the result, so a signed verdict
names the report it is for. The envelope is stored exactly as signed (in a
`text` column, since `jsonb` would rewrite it). Give `serve` the public key
with `--sign-pub` to publish it.

Anyone can then check a result; fetching the key needs no token:

```sh
curl -s http://127.0.0.1:8080/v1/signing-key > signing.pub
curl -s -H "Authorization: Bearer $REPROBOT_TOKEN" \
  http://127.0.0.1:8080/v1/reports/$ID/signed | reprobot verify --key signing.pub -
```

A fix check is signed too, as one envelope that holds the report id, both
runs and the verdict, and so is a bisect (the report run, every step and
the verdict). `reprobot verify` checks all three kinds and says which it
is:

```sh
curl -s -H "Authorization: Bearer $REPROBOT_TOKEN" \
  http://127.0.0.1:8080/v1/reports/$ID/fix/signed | reprobot verify --key signing.pub -
```

Results finished before the worker had a key are not signed afterwards.

### Keeping the key off the workers

With `--sign-key` the key sits on the same host as the job sandbox, so
code that escapes a sandbox could read it. To keep it elsewhere, start the
workers with `--sign-later` instead and run `reprobot signer` on a machine
that runs no reports:

```sh
reprobot worker ... --sign-later
reprobot signer --db postgres://... --sign-key /etc/reprobot/signing.key
```

A worker with `--sign-later` stores the exact JSON it would have signed
(as `text`, byte for byte) and no envelope. The signer hears each finished
job from Postgres, signs that JSON, stores the envelope in its place and
announces it, so a request waiting with `?wait=` answers once the result is
signed. It also looks every second (`--poll`), for times it was not
listening. Unsigned results are found through a partial index, so the look
does not slow down as results pile up. Several signers can run at once:
each skips the rows another one holds.

What this protects: someone who breaks out of a sandbox cannot take the
key, so they cannot sign verdicts of their own after they lose the host.
What it does not: while they control a worker, they can still store a
false result, and the signer will sign it. So still switch to a new key if
a worker host may have been reached; the signer host needs the same care
as the key.

`--sign-key` and `--sign-later` do not go together. While no signer runs,
results with `--sign-later` stay unsigned and `sign_pending`, and waiting
requests wait until their `wait` time is up.

## GitHub App

reprobot can take private vulnerability reports straight from GitHub. A
maintainer installs a GitHub App on the repository. When someone files a
private vulnerability report there, GitHub sends a `repository_advisory`
webhook with action `reported`; reprobot queues the report and posts the
verdict back as a comment on the advisory. The reporter and the maintainers
see it there.

### Setting up the App

The App is yours to register (Settings, Developer settings, GitHub Apps):

- Permission: **Repository security advisories**, read and write (read to
  get the webhook, write to comment).
- Subscribe to the **Repository advisory** event.
- Webhook URL: `https://<your serve address>/v1/github/webhook`, content
  type `application/json`, with a random secret of at least 16 characters.
- Make a private key and note the App's client ID (or app ID).

Then:

```sh
reprobot serve ... \
  --github-webhook-secret /etc/reprobot/github-webhook-secret \
  --github-app-id Iv23li... --github-app-key /etc/reprobot/github-app.pem

reprobot worker ... \
  --github-app-id Iv23li... --github-app-key /etc/reprobot/github-app.pem \
  --public-url https://reprobot.example.org
```

`--github-webhook-secret` turns on `POST /v1/github/webhook`. It needs no
API token: every delivery must carry a valid `X-Hub-Signature-256`, or it
gets `401`. The App key on `serve` is optional; with it, a report whose
reprobot block cannot be used gets a comment saying why. The worker needs
the key to post verdicts. `--public-url` adds a link to the result page.
For GitHub Enterprise Server, set `--github-api-url` on both.

Not tried against GitHub itself yet: the App is tested against GitHub's
documented payloads and a stand-in API. GitHub's API for comments on
advisories (`POST /repos/{owner}/{repo}/security-advisories/{ghsa}/comments`)
has been a public preview since October 2026 and works on public
repositories only, and its docs say the comment's author must be an
advisory collaborator, security manager or repository admin. If GitHub
refuses the comment, the verdict is still on the result page, and reprobot
tries the comment again, up to 8 times.

The repository is matched to a project by the project's `repo` (for
example `https://github.com/curl/curl.git`). A repository with no project,
or with more than one, is ignored.

### What the reporter writes

Most reports will have no reprobot part, and reprobot then stays silent. To
have a report checked, the reporter adds the repro.yaml and the files it
lists to the report text, as fenced blocks:

````markdown
```reprobot
version: 1
project: tinyparse
commit: 5e1f...
profile: asan
run:
  cmd: ["bin/tinyparse", "poc/input.bin"]
files:
  - input.bin
claim:
  sanitizer: address
  kind: heap-buffer-overflow
  frame: parse_header
```

```reprobot-file input.bin
yEFBQUFBQUFB...
```
````

A `reprobot-file` block is base64 (`base64 -w0 input.bin`), or the text as
is with `reprobot-file NAME text`. GitHub caps a report at 65535
characters, so files must be small; that fits most crash inputs. The
project in the repro.yaml must be the repository's project. File names
follow the same rules as uploads.

### What happens

- The answer to GitHub is `202` with `status` `queued`, `ignored` (another
  event or action, no project, no reprobot block) or `rejected` (a bad
  block; the reason is also posted as a comment). A redelivery of the same
  advisory is `200` with `status` `duplicate` and the first report: the
  advisory id is the idempotency key.
- The report has no owner, so only maintainer tokens read it in the API.
  Its reporter is `github:<login of the sender>`.
- When the job is done, the worker posts the verdict, the crash kind and
  first project function, the fix check if any, and the link. Text from
  the report or the program goes into code spans, so it cannot mention
  people or add Markdown.
- Comments wait in the database. A failed post (GitHub down, a bad key) is
  tried again after 30s, 1m, 2m and so on (at most an hour), 8 times in
  all; the last error is kept in `reports.github_comment_error`. A job that
  failed for good gets no comment. A comment is due from the moment its
  job finishes, and the workers look for due comments through an index
  that holds only those, so the look costs the same with a million
  reports as with ten.

Not built yet: the webhook does not set a `fix_commit` or `good_commit`, and new comments
on the advisory are not read (a reporter who fixes a block files a new
report). The tests use a delivery written from GitHub's documented schema
(`internal/github/testdata`); check it against a real delivery once the
App is registered.

## Jobs

A job is `queued`, `running`, `done` or `failed`.

- A worker claims a job with a lease and renews it every lease/3 while the
  job runs. If the worker dies, the lease expires and another worker takes
  the job. A worker that lost its lease cannot write a result.
- A report with a `fix_commit` runs both commits in one job. A runner error
  on either run retries the whole job.
- A report with a `good_commit` runs the whole bisect in the same job, so
  it holds its lease for longer; the heartbeat keeps it. A runner error on
  any step retries the whole job. Builds are cached per commit, so the
  retry is quick up to where it stopped.
- A runner error (Docker down, disk full) puts the job back in the queue
  after a backoff of 1s * 2^attempts (2s, then 4s; at most 5 minutes). After
  3 attempts the job is `failed`. Bad input is not an error: it gives a
  result with state `INVALID_INPUT`.
- A job whose lease expires on its last attempt becomes `failed`.

## Data layout

```
DATA/reports/<id>/repro.yaml   reporter files next to it (dirs 0700, files 0600)
DATA/tmp/                      uploads in progress
DATA/cache/                    default worker cache
```

## Tests

The store, worker and server tests need Postgres. By default they start a
`postgres:18-alpine` container with Docker and remove it at the end. Set
`REPROBOT_TEST_DATABASE_URL` to use an existing server instead (the user
must be allowed to create databases). Without either, these tests are
skipped.
