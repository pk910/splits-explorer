#!/bin/sh
# Starts or removes the original server for the parity tool.
#
#   setup.sh up <path to splits-indexer.dump>   start Postgres, restore the dump, start the server
#   setup.sh down                               stop everything and delete the database volume
#
# Needs docker and git. See README.md in this directory.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
web=$(cd "$here/../.." && pwd)
repo=$(git -C "$web" rev-parse --show-toplevel)
export UPSTREAM_DIR="$web/.work/upstream"
compose="docker compose -f $here/docker-compose.yml"

case "${1:-}" in
up)
  dump=${2:?usage: setup.sh up <path to splits-indexer.dump>}
  # The original server and its schema, as they are on branch main.
  rm -rf "$UPSTREAM_DIR"
  mkdir -p "$UPSTREAM_DIR"
  git -C "$repo" archive main | tar -x -C "$UPSTREAM_DIR"
  test -f "$UPSTREAM_DIR/server/db/schema.sql"

  $compose up -d --wait postgres
  $compose exec -T postgres pg_restore -U explorer -d explorer \
    --clean --if-exists --no-owner --no-privileges <"$dump"
  # Add back the two paging indexes that --clean dropped.
  sed -n '/^-- Additions (not in production)/,$p' "$UPSTREAM_DIR/server/db/schema.sql" |
    $compose exec -T postgres psql -U explorer -d explorer -v ON_ERROR_STOP=1
  $compose exec -T postgres psql -U explorer -d explorer -c analyze
  $compose up -d --build --wait server
  echo "original server: http://127.0.0.1:18080/graphql"
  ;;
down)
  $compose down -v
  rm -rf "$UPSTREAM_DIR"
  ;;
*)
  echo "usage: setup.sh up <dump> | down" >&2
  exit 2
  ;;
esac
