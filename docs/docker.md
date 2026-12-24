# Set up the service with Docker

This is the fastest way to get the [service](service/index.md). It starts the database, the server and a worker on one
computer. You need Linux on amd64, git, and Docker with the compose plugin. You do not have to install reprobot.

## 1. Start it

```sh
git clone https://github.com/DCchoudhury15/reprobot
cd reprobot/deploy
./setup.sh
docker compose up -d
```

`setup.sh` builds the image, makes your settings and prints a token for `admin`. **Copy the token now.** You cannot
read it from a file later.

The service listens on `127.0.0.1:8080`. Only this computer can reach it.

## 2. Send a report

`setup.sh` made a project file for jq as an example. Send a real report about jq. Put your token in the first line:

```sh
TOKEN=your-token
CVE=../eval/jq/cve-2023-50246
curl -H "Authorization: Bearer $TOKEN" \
  -F repro=@$CVE/repro.yaml -F file=@$CVE/num.json \
  http://127.0.0.1:8080/v1/reports
```

You get the id of the report. Open `http://127.0.0.1:8080/reports/ID` in a browser. When it asks for a password,
type the token. The user name can be anything.

The first report takes a few minutes, because the worker downloads the compiler image. After that, it takes about
20 seconds for a new build, and one second when the build is already there.

## What setup.sh made

| In the folder `deploy` | What it is |
|---|---|
| `.env` | Your settings: the password of the database, the data folder and the address |
| `etc/projects` | One [project file](project-file.md) for each project |
| `etc/tokens` | Who may use the service |
| `etc/signing.key` | Signs every result. Keep it secret. |
| `etc/signing.pub` | Checks the signatures. Everybody may have it. |
| `data` | Reports and builds |

Git ignores all of them, so you cannot commit a key by mistake. You can run `setup.sh` again at any time. It keeps
what is already there.

## Add a project

Put its [project file](project-file.md) into `etc/projects`. The file name must be the project id, for example
`etc/projects/curl.yaml`. You do not have to restart anything.

If the image in the project file is private, run `docker pull` for it on this computer first. The worker has no
login of its own.

## Add a person

```sh
docker compose run -T --rm --no-deps serve token alice >> etc/tokens
docker compose restart serve
```

You see the token on the screen once. [Tokens and who sees what](tokens.md) explains who can read which reports.

## Look after it

See what it does:

```sh
docker compose ps
docker compose logs -f worker
```

Get the newest version:

```sh
git pull
./setup.sh
docker compose up -d
```

Remove the builds that no check used for 30 days:

```sh
docker compose exec worker reprobot cache prune --cache "$PWD/data/cache"
```

Stop it. The reports stay:

```sh
docker compose down
```

## Make a backup

Save the database into a file:

```sh
docker compose exec -T db pg_dump -U reprobot reprobot > backup.sql
```

Copy this file to another place, together with `.env`, `etc` and `data/reports`.

To go back to it, put these files into the same folders. Then start with an empty database and fill it:

```sh
docker compose up -d --wait db
docker compose exec -T db psql -q -U reprobot reprobot < backup.sql
docker compose up -d
```

## Before others use it

- **Give it its own computer.** The worker runs code from strangers in containers. To start them, it controls Docker
  on this computer. Whoever gets into the worker controls the whole computer.
  [How each run is sealed off](sandbox.md) says what protects you and what does not.
- **Use HTTPS.** Put a web server such as nginx or Caddy in front, and let it do the encryption. Without it, tokens
  go over the network as plain text.
- **Think about the signing key.** Here it is on the same computer as the worker.
  [Sign every result](operations.md#sign-every-result) shows the safer way.

To listen on another address, change `REPROBOT_LISTEN` in `.env` and run `docker compose up -d` again.
