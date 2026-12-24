# Keep it running

This page is for the person who takes care of the [service](service/index.md).

## When something goes wrong

If a check cannot run, for example because Docker is down, the report goes back into the queue. reprobot tries it
3 times in all, and waits 2 and then 4 seconds in between. After that, the report is `failed`, and the field
`last_error` says why.

If a worker dies in the middle of a check, another worker takes the report after 5 minutes. You can change this
time with `--lease`.

A mistake in a report is not a failure. It gives the verdict `INVALID_INPUT`.

## Stop and restart

Stop `serve` and `worker` with Ctrl+C or a normal stop signal.

- `serve` finishes open requests, for up to 30 seconds.
- `worker` stops its checks and puts them back into the queue.

Nothing is lost. After an update, start the new version. It changes the database tables by itself if it has to.

## How many checks run at once

You do not have to set anything. A worker looks at the CPUs and the memory of the computer, and takes as many
reports as fit. On a laptop with 12 CPUs, that is 6. On a machine with 64 CPUs and enough memory, it is 32.

To leave room for other programs, give the worker less:

```sh
reprobot worker ... --cpus 8 --memory-mb 16000
```

## More than one worker

You can start workers on several machines. Each one needs:

- the same database,
- the same project files, and
- the data folder at **the same path** as on the server, for example over a network drive.

Every worker has its own folder for builds. By default this is `cache` in the data folder. On several machines, give
each worker a folder on its own disk with `--cache`.

Run only one worker on one machine. Two workers on one machine do not know about each other and can use too much
memory.

## Sign every result

Make a [key](signed-results.md) first. Then choose where it lives.

=== "On a separate machine (safer)"

    The workers only save the results. Another program, on a machine that runs no reports, signs them:

    ```sh
    reprobot worker ... --sign-later
    reprobot signer --db postgres://... --sign-key signing.key
    ```

    If somebody breaks out of a container on a worker, they cannot take the key.

=== "On the worker (simpler)"

    ```sh
    reprobot worker ... --sign-key signing.key
    ```

    The key is on the same machine that runs code from strangers.

In both cases, give the public key to the server, so that others can download it:

```sh
reprobot serve ... --sign-pub signing.pub
```

Anyone can then check a result:

```sh
curl -s http://127.0.0.1:8080/v1/signing-key > signing.pub
curl -s -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:8080/v1/reports/$ID/signed | reprobot verify --key signing.pub -
```

If you think that somebody got into a worker machine, make a new key. While they were in, they could also save a
false result, and the signer would sign it.

## Clean up

- **Builds** stay until you remove them. Run this once a day, for example with cron:

    ```sh
    reprobot cache prune --cache data/cache
    ```

    It removes the builds that no check used for 30 days.

- **Reports** are never removed by reprobot. There is no command for it yet.

## What to back up

| What | Why |
|---|---|
| The database | All reports and results |
| `data/reports` | The files that reporters sent |
| The signing key | You cannot make the same key again |
| `projects` and `tokens` | Your settings |

You do not need a copy of `data/cache`. reprobot can build it again.

## Is it alive?

`GET /healthz` answers `ok`. It answers with status 503 when the database cannot be reached. It needs no token.

Both programs write one line for each event to stderr. A finished check looks like this:

```text
2026/12/24 12:27:28 INFO job done worker=host-258488/0 job=1 report=d982c9f4-4a2f-4c84-9841-818349eb3488 attempt=1 state=REPRODUCED_AS_CLAIMED fix=FIXED
```

??? note "If you use PgBouncer"

    PostgreSQL tells the programs about new and finished reports at once. PgBouncer in transaction mode does not pass
    these messages on. Everything still works, but slower: workers look for new reports once a second, and a request
    with `?wait=` can take its full wait time. To avoid this, connect `serve`, `worker` and `signer` directly to
    PostgreSQL.
