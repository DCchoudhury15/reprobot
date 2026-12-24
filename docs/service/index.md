# Set up the service

The service takes reports over HTTP and checks them in the background. Use it when more than one person sends
reports, or when you want to keep the results.

It has three parts:

```mermaid
flowchart LR
  R[Reporter] -->|sends a report| S[reprobot serve]
  S <--> D[(PostgreSQL)]
  D <--> W[reprobot worker]
```

| Part | What it does |
|---|---|
| `reprobot serve` | Takes reports and shows results. |
| PostgreSQL | Keeps the queue, the reports and the results. |
| `reprobot worker` | Takes the next report from the queue, builds, runs, and saves the result. |

The fastest way is [with Docker](../docker.md). It starts all three with a few commands.

This page shows how to do each step yourself, on one computer. You need [reprobot installed](../install.md).

## 1. Start a database

If you have a PostgreSQL server, make a new empty database there and go to step 2. If not, start one with
Docker:

```sh
docker run -d --name reprobot-db \
  -e POSTGRES_USER=reprobot -e POSTGRES_PASSWORD=change-me -e POSTGRES_DB=reprobot \
  -p 127.0.0.1:5432:5432 -v reprobot-db:/var/lib/postgresql \
  postgres:18-alpine
```

reprobot makes its own tables when it starts. The tests use PostgreSQL 18.

## 2. Make the folders

```sh
mkdir -p ~/reprobot-service/projects ~/reprobot-service/data
cd ~/reprobot-service
```

Put one [project file](../project-file.md) for each project into `projects`. The file name must be the project id,
for example `projects/jq.yaml`. To try it with jq:

```sh
curl -fsSL -o projects/jq.yaml \
  https://raw.githubusercontent.com/DCchoudhury15/reprobot/main/eval/jq/project.yaml
```

## 3. Make a token

A token is a password for a person or a program:

```sh
reprobot token alice >> tokens
```

This prints the token once. Copy it now. The file `tokens` holds only a hash of it, so you cannot read the
token from there later. [Tokens and who sees what](../tokens.md) explains the rest.

## 4. Start the server

```sh
export PGPASSWORD=change-me
reprobot serve --db postgres://reprobot@127.0.0.1:5432/reprobot \
  --data data --projects projects --tokens tokens
```

It listens on `127.0.0.1:8080`. Only this computer can reach it.

## 5. Start a worker

In a second terminal:

```sh
cd ~/reprobot-service
export PGPASSWORD=change-me
reprobot worker --db postgres://reprobot@127.0.0.1:5432/reprobot \
  --data data --projects projects
```

The worker must see the same `data` and `projects` folders as the server.

## 6. Send a report

In a third terminal, get the [example report](../../eval/jq/cve-2023-50246/repro.yaml):

```sh
E=https://raw.githubusercontent.com/DCchoudhury15/reprobot/main/eval/jq/cve-2023-50246
curl -fsSLO $E/repro.yaml -fsSLO $E/num.json
```

Then send it. Put your token from step 3 in the first line:

```sh
TOKEN=your-token
curl -H "Authorization: Bearer $TOKEN" \
  -F repro=@repro.yaml -F file=@num.json \
  http://127.0.0.1:8080/v1/reports
```

You get the id of the report. Open `http://127.0.0.1:8080/reports/ID` in a browser. When it asks for a
password, type the token. The user name can be anything.

## Before others use it

- **Use HTTPS.** Put a web server such as nginx or Caddy in front, and let it do the encryption. Without it,
  tokens go over the network as plain text.
- **Always use `--tokens`.** Security reports are secret until the bug is fixed. Without tokens, `serve`
  refuses every address except your own computer.
- **Think about where the worker runs.** It runs code from strangers in containers. Give it its own machine if
  you can, with nothing else important on it. [How each run is sealed off](../sandbox.md) says what protects you
  and what does not.

Then read [Keep it running](../operations.md).
