# Commands

Every command, with all its options.

| Command | What it does |
|---|---|
| [`reprobot run`](#reprobot-run) | Checks one report |
| [`reprobot init`](#reprobot-init) | Writes a first project file |
| [`reprobot serve`](#reprobot-serve) | Takes reports over HTTP |
| [`reprobot worker`](#reprobot-worker) | Checks the reports that `serve` took |
| [`reprobot signer`](#reprobot-signer) | Signs results on a separate machine |
| [`reprobot token`](#reprobot-token) | Makes a token for the service |
| [`reprobot keygen`](#reprobot-keygen) | Makes a key for signing |
| [`reprobot verify`](#reprobot-verify) | Checks a signed result |
| [`reprobot cache prune`](#reprobot-cache-prune) | Removes old builds |
| `reprobot version` | Prints the version |

`run`, `init`, `serve`, `worker`, `signer` and `cache prune` show their options with `--help`.

## reprobot run

Checks one report on this computer.

```sh
reprobot run --project project.yaml [options] repro.yaml
```

The options must come before `repro.yaml`.

| Option | What it does | Default |
|---|---|---|
| `--project FILE` | The [project file](project-yaml.md) | required |
| `--cache DIR` | Where to keep downloaded code and builds | `~/.cache/reprobot` |
| `--parallel N` | How many runs go at the same time | 0: as many as fit |
| `--fix COMMIT` | Also runs the report on this commit, and says if the [fix works](../check-a-fix.md) | |
| `--bisect GOOD` | Finds the [commit that added the bug](../bisect.md), starting from this good commit | |
| `--json` | Prints the [full result](result.md) as JSON | |
| `--sign-key KEY` | Prints the result [with a signature](../signed-results.md) | |

`--fix` and `--bisect` do not go together. `--json` and `--sign-key` do not go together either, because the signed
result already holds the JSON.

| Exit code | Meaning |
|---|---|
| 0 | `REPRODUCED_AS_CLAIMED`. With `--fix`: `FIXED`. With `--bisect`: `FOUND`. |
| 1 | Any other verdict |
| 2 | Wrong command line |
| 3 | reprobot could not do its work |

When you run it in a terminal, it also prints which build is running. In a script it prints only the result.

## reprobot init

Looks at a repository and writes a first [project file](../project-file.md) to the screen.

```sh
reprobot init --repo URL [options] > project.yaml
```

| Option | What it does | Default |
|---|---|---|
| `--repo URL` | The git address or the folder of the project | required |
| `--commit REV` | The commit, tag or branch to look at | the newest one |
| `--id ID` | The project id | the name of the repository |
| `--configure ARGS` | More options for `./configure`, `cmake`, `meson setup` or `make` | |
| `--cflags FLAGS` | More options for the compiler | |
| `--image IMAGE` | The Docker image to build in | `gcc:15` |
| `--cache DIR` | Where to keep downloaded code and builds | `~/.cache/reprobot` |
| `--no-build` | Does not build. You fill in `outputs` yourself. | |

The exit code is 0 when the file is complete, 1 when something is missing or went wrong, and 2 for a wrong command
line.

## reprobot serve

Takes reports over [HTTP](api.md) and shows the results.

```sh
reprobot serve --db URL --data DIR --projects DIR --tokens FILE
```

| Option | What it does | Default |
|---|---|---|
| `--db URL` | The PostgreSQL database | required |
| `--data DIR` | Where to keep the files of the reports | required |
| `--projects DIR` | The folder with one `ID.yaml` for each project | required |
| `--tokens FILE` | The file with the [tokens](../tokens.md) | none: open to all who reach it |
| `--addr ADDRESS` | The address to listen on | `127.0.0.1:8080` |
| `--insecure-no-auth` | Allows another address without `--tokens` | off |
| `--reports-per-hour N` | How many reports one token may send in an hour. 0 means no limit. | 20 |
| `--sign-pub FILE` | The public key to give out at `/v1/signing-key` | |
| `--github-webhook-secret FILE` | Turns on [reports from GitHub](../github-app.md) | |
| `--github-app-id ID` | The client ID of the GitHub App | |
| `--github-app-key FILE` | The private key of the GitHub App | |
| `--github-api-url URL` | The address of the GitHub API | `https://api.github.com` |

## reprobot worker

Takes reports from the queue and checks them.

```sh
reprobot worker --db URL --data DIR --projects DIR
```

| Option | What it does | Default |
|---|---|---|
| `--db URL` | The PostgreSQL database | required |
| `--data DIR` | The same folder that `serve` uses, at the same path | required |
| `--projects DIR` | The folder with the project files | required |
| `--cache DIR` | Where to keep downloaded code and builds | `cache` in the data folder |
| `--concurrency N` | How many reports to check at the same time | 0: as many as fit, at least 2 |
| `--parallel N` | How many runs of one report go at the same time | 0: as many as fit |
| `--cpus N` | How many CPUs all builds and runs may use together | 0: all of them |
| `--memory-mb N` | How much memory all builds and runs may use together | 0: all but a tenth, and at least 1 GB stays free |
| `--lease TIME` | After this time, another worker takes over a report from a dead worker | `5m` |
| `--poll TIME` | How often to look for work when no message comes | `1s` |
| `--sign-key KEY` | Signs every result with this key | |
| `--sign-later` | Leaves the signing to `reprobot signer` | off |
| `--github-app-id ID` | The client ID of the GitHub App, to write comments | |
| `--github-app-key FILE` | The private key of the GitHub App | |
| `--github-api-url URL` | The address of the GitHub API | `https://api.github.com` |
| `--public-url URL` | The address of the service, for links in comments | |

## reprobot signer

Signs the results that workers saved with `--sign-later`.

```sh
reprobot signer --db URL --sign-key signing.key
```

| Option | What it does | Default |
|---|---|---|
| `--db URL` | The PostgreSQL database | required |
| `--sign-key KEY` | The private key | required |
| `--poll TIME` | How often to look for new results when no message comes | `1s` |

## reprobot token

Makes a token for a person or a program.

```sh
reprobot token NAME >> tokens
```

The token itself is shown once on the screen. The line for the tokens file goes to the file.

## reprobot keygen

Makes a new pair of keys: `DIR/signing.key` (secret) and `DIR/signing.pub` (public). It prints the id of the key.

```sh
reprobot keygen DIR
```

## reprobot verify

Checks a signed result.

```sh
reprobot verify --key signing.pub result.json
```

Use `-` in place of the file to read from a pipe. The exit code is 0 when the signature is good, 1 when it is not, and
2 for a wrong command line.

## reprobot cache prune

Removes builds that no check used for some time. Downloaded code stays.

```sh
reprobot cache prune [options]
```

| Option | What it does | Default |
|---|---|---|
| `--cache DIR` | The folder to clean. For a worker, use the `cache` folder in its data folder. | `~/.cache/reprobot` |
| `--unused-for AGE` | Removes builds that were not used for this time, like `7d`, `12h` or `90m` | `30d` |
| `--dry-run` | Only shows what it would remove | off |

## Environment variables

| Name | What it does |
|---|---|
| `XDG_CACHE_HOME` | The parent folder of the default cache |
| `DOCKER_HOST` | Which Docker to use |
| `REPROBOT_DOCKER_CLI` | With `1`, reprobot starts containers with the `docker` command and does not talk to Docker directly. This is slower. |
