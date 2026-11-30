#!/usr/bin/env bash
# servicekit and @panyam/servicekit-client share one version: the release tag,
# and the version in clients/typescript/package.json. Given a tag (v0.1.8), fails
# when package.json says otherwise. publish-npm.yml runs it with the tag before
# publishing; CI runs it without one to check that package.json has a version.
#
#   scripts/check-versions.sh [tag]
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
got=$(node -p "require('$root/clients/typescript/package.json').version")
[ -n "$got" ] || { echo "clients/typescript/package.json has no version" >&2; exit 1; }

if [ $# -gt 0 ] && [ "${1#v}" != "$got" ]; then
  echo "tag $1 doesn't match clients/typescript/package.json's $got" >&2
  exit 1
fi
echo "all at $got"
