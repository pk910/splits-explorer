#!/usr/bin/env bash
# Builds the site and copies it to the web server.
#
#   deploy/web/deploy.sh <settings file>
#
# The settings file holds the build settings of web/README.md plus where the
# site goes, see deploy.example.env. A build that came out without the
# WalletConnect project id is not copied.
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 <settings file>" >&2
  exit 2
fi

set -a
# shellcheck disable=SC1090
. "$1"
set +a

: "${NEXT_PUBLIC_WALLETCONNECT_PROJECT_ID:?not set in $1}"
: "${DEPLOY_TARGET:?not set in $1}"

host="${DEPLOY_TARGET%%:*}"
path="${DEPLOY_TARGET#*:}"
ssh="ssh -p ${DEPLOY_SSH_PORT:-22}"

cd "$(dirname "$0")/../../web"

if [ -n "$(git status --porcelain -- .)" ]; then
  echo "web/ has uncommitted changes" >&2
  exit 1
fi

pnpm install --frozen-lockfile
rm -rf out
pnpm build

if ! grep -rqF "$NEXT_PUBLIC_WALLETCONNECT_PROJECT_ID" out/_next; then
  echo "the build does not contain the WalletConnect project id" >&2
  exit 1
fi

# Files under _next/static carry a hash in their name. The ones of earlier
# builds stay for two weeks, for pages that visitors still have open.
rsync -a --delete --filter='P /_next/static/**' --chown=www-data:www-data \
  -e "$ssh" out/ "$DEPLOY_TARGET/"
$ssh "$host" "find '$path/_next/static' -type f -mtime +14 -delete"

echo "deployed $(git rev-parse --short HEAD) to $DEPLOY_TARGET"
