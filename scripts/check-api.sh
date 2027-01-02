#!/usr/bin/env bash
# No exported signature may mention gorilla/websocket, so the library can change
# without breaking callers (PR 104). Two checks:
#   1. http/socket.go is the only non-test file that imports it. internal/, cmd/
#      and hybrid/demo are not API, so they may.
#   2. go doc for http/ shows no type from it.
#
#   scripts/check-api.sh
set -euo pipefail
cd "$(dirname "$0")/.."

lib='"github.com/gorilla/websocket"'
bad=$(git ls-files --cached --others --exclude-standard -- '*.go' |
  grep -vE '(_test\.go$|^internal/|^cmd/|^hybrid/demo/|^http/socket\.go$)' |
  tr '\n' '\0' | xargs -0 grep -lF "$lib" /dev/null || true)
if [ -n "$bad" ]; then
  echo "only http/socket.go may import gorilla/websocket. Use http.Socket, http.Upgrader or http.CloseError in:" >&2
  echo "$bad" | sed 's/^/  /' >&2
  exit 1
fi

doc=$(go doc -all ./http)
if leaks=$(grep -nE '\bwebsocket\.[A-Z]' <<<"$doc"); then
  echo "the http package's API mentions gorilla/websocket:" >&2
  echo "$leaks" | sed 's/^/  /' >&2
  exit 1
fi
