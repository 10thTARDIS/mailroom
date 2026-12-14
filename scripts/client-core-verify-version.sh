#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Usage: client-core-verify-version.sh VERSION TARBALL
#
# Fail unless the package.json INSIDE the packed tarball says VERSION. The release
# workflow calls this before anything is attached to a release, so a tarball whose
# version differs from its tag (a stale package.json, a failed version stamp) can
# never be published under that tag (ADR-060 section 1).
set -eu
[ $# -eq 2 ] || { echo "usage: $0 VERSION TARBALL" >&2; exit 2; }
WANT="$1"; TARBALL="$2"
[ -f "$TARBALL" ] || { echo "FAIL: no such tarball: $TARBALL" >&2; exit 1; }
GOT=$(tar -xzOf "$TARBALL" package/package.json | node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>console.log(JSON.parse(s).version))')
if [ "$GOT" != "$WANT" ]; then
  echo "FAIL: the packed package.json says version '$GOT' but the release is '$WANT'; nothing will be attached." >&2
  exit 1
fi
echo "ok: $(basename "$TARBALL") carries version $GOT"
