#!/bin/sh
# Prepares this folder for docker compose. It builds the image and makes
#
#   .env              the settings, with a random database password
#   data/             reports, builds and copies of the projects
#   etc/projects/     one file per project, with jq as an example
#   etc/signing.key   signs the results (etc/signing.pub checks them)
#   etc/tokens        who may use the API, with a first token for "admin"
#
# It keeps what is already there, so it is safe to run again.
set -eu
umask 077
cd "$(dirname "$0")"

say() { printf '%s\n' "$*" >&2; }

if ! docker compose version >/dev/null 2>&1; then
  say "This needs Docker with the compose plugin: https://docs.docker.com/engine/install/"
  exit 1
fi
if [ "$(uname -m)" != x86_64 ]; then
  say "reprobot runs on Linux on amd64 only, and this machine is $(uname -m)."
  exit 1
fi

# Projects are built as this user, so it must not be root.
uid=$(id -u) gid=$(id -g)
if [ "$uid" = 0 ]; then uid=10001 gid=10001; fi

if [ ! -f .env ]; then
  cat > .env <<ENV
REPROBOT_UID=$uid
REPROBOT_GID=$gid
# The group that may use the Docker socket.
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
# An absolute path. It is the same inside and outside of the containers.
REPROBOT_DATA=$(pwd)/data
POSTGRES_PASSWORD=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
# Where the API listens on this machine.
REPROBOT_LISTEN=127.0.0.1:8080
ENV
  say "made .env"
fi
# shellcheck source=/dev/null
. ./.env

docker compose build --quiet serve
image=$(docker compose config --images | grep '/reprobot:' | head -n 1)

mkdir -p "$REPROBOT_DATA" etc/projects
if [ -z "$(ls etc/projects)" ]; then
  cp ../eval/jq/project.yaml etc/projects/jq.yaml
  say "made etc/projects/jq.yaml, an example"
fi
if [ ! -f etc/signing.key ]; then
  docker run --rm --user "$(id -u):$(id -g)" --volume "$(pwd)/etc:/etc/reprobot" "$image" keygen /etc/reprobot >/dev/null
  say "made etc/signing.key and etc/signing.pub"
fi
if [ ! -f etc/tokens ]; then
  # A "*" as the third field lets it read the reports of every project.
  line=$(docker run --rm "$image" token admin)
  printf '%s *\n' "$line" > etc/tokens
fi
if [ "$(id -u)" = 0 ]; then
  chown -R "$REPROBOT_UID:$REPROBOT_GID" "$REPROBOT_DATA" etc
fi

say
say "Ready. Start it with: docker compose up -d"
