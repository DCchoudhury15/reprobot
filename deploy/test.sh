#!/usr/bin/env bash
# Starts the service with docker compose in a folder of its own, sends it a
# real CVE of jq, and checks the verdict and its signature. Then it stops and
# removes it all, except for the image. CI runs it; it needs Docker, curl and
# jq, and about two minutes the first time.
set -euo pipefail
cd "$(dirname "$0")/.."

work=$(mktemp -d)
export COMPOSE_PROJECT_NAME="reprobot-test-$$"
mkdir "$work/deploy" "$work/eval" "$work/eval/jq"
cp deploy/compose.yaml deploy/setup.sh "$work/deploy/"
cp eval/jq/project.yaml "$work/eval/jq/"
cp -r Dockerfile .dockerignore LICENSE go.mod go.sum cmd internal "$work/"
cve=$PWD/eval/jq/cve-2023-50246
cd "$work/deploy"

finish() {
  code=$?
  if [ $code != 0 ]; then
    docker compose logs --no-color --tail 60 || true
  fi
  docker compose down --volumes --timeout 45 >/dev/null 2>&1 || true
  rm -rf "$work"
  exit $code
}
trap finish EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }

./setup.sh 2> setup.log || { cat setup.log; fail "setup.sh"; }
token=$(sed -n '/^token for admin/{n;p;}' setup.log)
[ -n "$token" ] || fail "setup.sh printed no token"
cp .env env.before
./setup.sh 2> again.log || { cat again.log; fail "setup.sh, the second time"; }
cmp -s .env env.before || fail "setup.sh made new settings the second time"
if grep -q "token for" again.log; then fail "setup.sh made a new token the second time"; fi

# Any free port, so that a reprobot that already runs is not in the way.
sed -i 's/^REPROBOT_LISTEN=.*/REPROBOT_LISTEN=127.0.0.1:0/' .env
docker compose up --detach --wait --quiet-pull
url=http://$(docker compose port serve 8080)
echo "running at $url"

status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
[ "$(status "$url/healthz")" = 200 ] || fail "healthz"
[ "$(status "$url/v1/reports/x")" = 401 ] || fail "a request without a token must get 401"

report=$(curl -sS --fail-with-body -H "Authorization: Bearer $token" \
  -F "repro=@$cve/repro.yaml" -F "file=@$cve/num.json" "$url/v1/reports")
id=$(jq -r .report_id <<< "$report")
echo "sent report $id"
for _ in $(seq 20); do
  curl -sS -H "Authorization: Bearer $token" "$url/v1/reports/$id?wait=45" > report.json
  state=$(jq -r .state report.json)
  case "$state" in done | failed) break ;; esac
done
jq '{state, last_error, verdict: .result.state, reason: .result.reason, signed}' report.json
[ "$state" = "done" ] || fail "the job is $state"
[ "$(jq -r .result.state report.json)" = REPRODUCED_AS_CLAIMED ] || fail "the verdict"

# The signature, checked with the public key that the API serves.
curl -sS "$url/v1/signing-key" > signing.pub
curl -sS -H "Authorization: Bearer $token" "$url/v1/reports/$id/signed" > signed.json
chmod 644 signing.pub signed.json && chmod 755 .
image=$(docker compose config --images | grep '/reprobot:' | head -n 1)
docker run --rm --volume "$PWD:/w:ro" "$image" verify --key /w/signing.pub /w/signed.json > verified.txt
head -n 2 verified.txt

# Nothing in the containers ran as root, and no sandbox is left.
for s in serve worker; do
  [ "$(docker compose exec -T "$s" id -u)" != 0 ] || fail "$s runs as root"
done
left=$(docker ps -aq --filter label=reprobot=1)
[ -z "$left" ] || fail "sandboxes left: $left"
echo "ok"
