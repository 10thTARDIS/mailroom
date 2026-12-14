#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Usage: client-core-pack.sh VERSION OUTDIR
#
# Build @mailroom/client-core at VERSION and leave in OUTDIR:
#   mailroom-client-core-VERSION.tgz          the package, as `npm pack` makes it
#   mailroom-client-core-VERSION.tgz.sha512   its SHA-512 integrity (sha512-<base64>,
#                                             the form npm and lockfiles use)
# VERSION is the release version without the leading v. It is stamped into
# package.json (in the working tree only; nothing is committed), then the PACKED
# package.json is checked against it (client-core-verify-version.sh) before the
# integrity is written. Requires `npm ci` at the repository root first.
set -eu
[ $# -eq 2 ] || { echo "usage: $0 VERSION OUTDIR" >&2; exit 2; }
VERSION="$1"; OUT="$2"
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
mkdir -p "$OUT"; OUT="$(cd "$OUT" && pwd)"
cd "$ROOT/packages/client-core"
npm pkg set "version=$VERSION"
npm run build
FILE="mailroom-client-core-$VERSION.tgz"
rm -f "$OUT"/mailroom-client-core-*.tgz*
npm pack --loglevel=warn --pack-destination "$OUT" >/dev/null
[ -f "$OUT/$FILE" ] || { echo "FAIL: expected $OUT/$FILE after npm pack; found: $(ls "$OUT")" >&2; exit 1; }
sh "$ROOT/scripts/client-core-verify-version.sh" "$VERSION" "$OUT/$FILE"
node -e 'const c=require("crypto"),f=require("fs");console.log("sha512-"+c.createHash("sha512").update(f.readFileSync(process.argv[1])).digest("base64"))' "$OUT/$FILE" > "$OUT/$FILE.sha512"
echo "packed $FILE: $(cat "$OUT/$FILE.sha512")"
