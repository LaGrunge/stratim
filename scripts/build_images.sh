#!/usr/bin/env bash
#
# Build the Stratim server, agent, autoscaler and secrets extension images
# from this checkout and push them to Docker Hub:
#
#   lagrunge/stratim-server       linux/amd64
#   lagrunge/stratim-agent        linux/amd64, linux/arm64
#   lagrunge/stratim-autoscaler   linux/amd64
#   lagrunge/stratim-secrets-aws  linux/amd64
#   lagrunge/stratim-perfreport   linux/amd64, linux/arm64 (the perf report plugin)
#
# Each is tagged with the short commit and with `next`. The binaries are
# built here (Go on the host, the UI in a node container) and only copied
# into the images, so a build needs no Go or node toolchain inside Docker.
#
# Needs `docker login` to Docker Hub as lagrunge beforehand.

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO_PREFIX="${REPO_PREFIX:-lagrunge/stratim}"
PUSH=1
SKIP_UI=0

log() { printf '\033[1;34m==>\033[0m %s\n' "$*" >&2; }
die() { printf '\033[1;31merror\033[0m %s\n' "$*" >&2; exit 1; }

usage() {
  cat >&2 <<EOF
Usage: ${0##*/} [options]

  -n, --no-push     build the images locally (linux/amd64 only), push nothing
      --prefix NAME image name prefix (default: $REPO_PREFIX)
      --skip-ui     reuse the UI already built in web-next/dist
  -h, --help        this help
EOF
  exit "${1:-0}"
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -n|--no-push) PUSH=0; shift ;;
    --prefix)  [[ $# -ge 2 ]] || die "$1 needs a value"; REPO_PREFIX="$2"; shift 2 ;;
    --skip-ui) SKIP_UI=1; shift ;;
    -h|--help) usage 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
done

cd "$SRC"
[[ -z "$(git status --porcelain --untracked-files=no)" ]] || die "$SRC has uncommitted changes; images must match a commit"
SHA="$(git rev-parse --short HEAD)"
VERSION="$(git describe --tags --always 2>/dev/null || echo "$SHA")"
MODULE="go.woodpecker-ci.org/woodpecker/v3"

STAGE="$(mktemp -d)"
SMOKE_TAG="$REPO_PREFIX-server:smoke-$SHA"
# the containers of smoke_ui, and their network
SMOKE_NAME="stratim-smoke-$SHA-$$"
cleanup() {
  rm -rf "$STAGE"
  docker rm -f -v "$SMOKE_NAME-server" "$SMOKE_NAME-db" >/dev/null 2>&1 || true
  docker network rm "$SMOKE_NAME" >/dev/null 2>&1 || true
  docker image rm -f "$SMOKE_TAG" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# the web UI, which the server embeds
if (( SKIP_UI )); then
  [[ -f web-next/dist/index.html && "$(cat web-next/dist/index.html)" != "test" ]] || die "no built UI in web-next/dist"
  # a production build has the base the server replaces; a fixture build
  # (base /) would load nothing under a root path
  grep -q '"/BASE_PATH/assets/' web-next/dist/index.html ||
    die "web-next/dist is not a production build (no /BASE_PATH/assets/ in its index.html): pnpm build"
else
  # the node image of CI, so that the UI is built as CI builds it
  NODE_IMAGE="$(sed -n "s/^ *node: '\([^']*\)',\$/\1/p" .woodpecker/ci.libsonnet)"
  [[ -n $NODE_IMAGE ]] || die "no node image in .woodpecker/ci.libsonnet"
  log "building web-next ($VERSION) in $NODE_IMAGE"
  docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \
    -v "$SRC/web-next:/web-next" -w /web-next "$NODE_IMAGE" \
    sh -c 'npx --yes get-pnpm && export PNPM_HOME="$HOME/.local/share/pnpm" PATH="$HOME/.local/share/pnpm/bin:$PATH" &&
      pnpm install --frozen-lockfile && pnpm build'
fi

build() { # build <binary> <package> <ldflags> <arch>...
  local bin="$1" pkg="$2" ldflags="$3"; shift 3
  local arch dir="${bin#woodpecker-}"
  dir="${dir#stratim-}"
  for arch in "$@"; do
    log "building $bin for linux/$arch"
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -tags grpcnotrace \
      -ldflags "-s -w $ldflags" -o "$STAGE/$dir/linux_$arch/$bin" "$pkg"
  done
}

# CGO off: Stratim runs on MariaDB, so the server needs no sqlite.
build woodpecker-server "$MODULE/cmd/server" "-X $MODULE/version.Version=$VERSION" amd64
build woodpecker-agent "$MODULE/cmd/agent" "-X $MODULE/version.Version=$VERSION" amd64 arm64
build woodpecker-autoscaler "$MODULE/autoscaler/cmd/woodpecker-autoscaler" \
  "-X $MODULE/autoscaler/version.Version=$VERSION" amd64
build stratim-secrets-aws "$MODULE/cmd/secrets-aws" "" amd64
build stratim-perfreport "$MODULE/tools/perfreport" "" amd64 arm64

image() { # image <name> <platforms>
  local name="$1" platforms="$2" out
  if (( PUSH )); then out=--push; else out=--load; fi
  # --load takes a single platform only
  (( PUSH )) || platforms="linux/amd64"
  log "image $REPO_PREFIX-$name:$SHA ($platforms)"
  docker buildx build $out --platform "$platforms" \
    --label "org.opencontainers.image.source=https://github.com/LaGrunge/stratim" \
    --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" \
    --label "org.opencontainers.image.version=$VERSION" \
    -f "$SRC/docker/Dockerfile.$name.prebuilt" \
    -t "$REPO_PREFIX-$name:$SHA" -t "$REPO_PREFIX-$name:next" "$STAGE"
}

# The server evaluates jsonnet configs in children of its own binary; make
# sure that works inside the image before anything is pushed.
smoke_jsonnet() {
  local out
  log "checking jsonnet evaluation in the server image"
  docker buildx build --load --platform linux/amd64 -q \
    -f "$SRC/docker/Dockerfile.server.prebuilt" -t "$SMOKE_TAG" "$STAGE" >/dev/null
  out="$(printf '%s' '{"config":"check.jsonnet","sources":{"check.jsonnet":"local s = import '"'"'stratim.libsonnet'"'"'; s.workflow([])"}}' |
    docker run --rm -i -e STRATIM_JSONNET_MEMORY=1073741824 "$SMOKE_TAG" __stratim-jsonnet-eval 2>&1)" ||
    die "the server image cannot evaluate jsonnet: $out"
  [[ "$out" == *'"steps"'* ]] || die "unexpected jsonnet output from the server image: $out"
}

# The server has no other web UI than the one it embeds; make sure the image
# serves it, page and script, before anything is pushed. The server needs a
# database to start.
smoke_ui() {
  local db="$SMOKE_NAME-db" server="$SMOKE_NAME-server" url="" page script
  log "checking the web UI of the server image"
  docker network create "$SMOKE_NAME" >/dev/null
  docker run -d --name "$db" --network "$SMOKE_NAME" --tmpfs /var/lib/mysql \
    -e MARIADB_DATABASE=stratim -e MARIADB_ALLOW_EMPTY_ROOT_PASSWORD=yes docker.io/mariadb:13.0 >/dev/null
  # shellcheck disable=SC2016 # expanded by the inner shell
  timeout 120 bash -c 'until docker exec "$1" healthcheck.sh --connect --innodb_initialized >/dev/null 2>&1; do sleep 1; done' _ "$db" ||
    die "the database to check the server image with does not start: $(docker logs --tail 20 "$db" 2>&1)"
  docker run -d --name "$server" --network "$SMOKE_NAME" -p 127.0.0.1::8000 \
    -e WOODPECKER_HOST=http://127.0.0.1:8000 -e WOODPECKER_AGENT_SECRET=smoke \
    -e WOODPECKER_GITHUB=true -e WOODPECKER_FORGE_CLIENT=smoke -e WOODPECKER_FORGE_SECRET=smoke \
    -e WOODPECKER_DATABASE_DRIVER=mysql -e WOODPECKER_DATABASE_DATASOURCE="root@tcp($db:3306)/stratim?parseTime=true" \
    "$SMOKE_TAG" >/dev/null
  url="http://$(docker port "$server" 8000/tcp)"
  page="$(curl -fsS --retry 60 --retry-delay 1 --retry-all-errors --max-time 5 "$url/" 2>/dev/null)" ||
    die "the server image does not serve its web UI: $(docker logs --tail 20 "$server" 2>&1)"
  [[ "$page" == "$(sed 's#/BASE_PATH##g' web-next/dist/index.html)" ]] ||
    die "the server image serves at / what is not the page of web-next/dist: ${page:0:500}"
  script="$(grep -o '/assets/[^"]*\.js' <<<"$page" | head -n 1)"
  curl -fsS --max-time 5 -o /dev/null "$url${script:-/assets/none.js}" ||
    die "the server image does not serve the script of its web UI: $script"
  docker rm -f -v "$server" "$db" >/dev/null
  docker network rm "$SMOKE_NAME" >/dev/null
}

smoke_jsonnet
smoke_ui
image server linux/amd64
image agent linux/amd64,linux/arm64
image autoscaler linux/amd64
image secrets-aws linux/amd64
image perfreport linux/amd64,linux/arm64

log "done: $REPO_PREFIX-{server,agent,autoscaler,secrets-aws,perfreport}:$SHA"
echo "$SHA"
