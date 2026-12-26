#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
#
# Fetch the model for search by meaning (ADR-067) into a directory: the files that
# internal/embed expects, at one revision, checked against the same sums. The image
# build and the search tests use it; a running server never downloads anything.
#
# Usage: scripts/search-model.sh <directory>
set -eu
DIR=${1:?usage: search-model.sh <directory>}
FROM=https://huggingface.co/minishlab/potion-base-8M/resolve/bf8b056651a2c21b8d2565580b8569da283cab23

mkdir -p "$DIR"
# TestScriptFetchesTheExpectedModel compares these with internal/embed.
while read -r sum name; do
  if ! echo "$sum  $DIR/$name" | sha256sum -c - >/dev/null 2>&1; then
    # A stalled download counts as a failed one, and both are tried again.
    curl -fsSL --retry 5 --retry-all-errors --retry-delay 3 --connect-timeout 20 --max-time 300 \
      -o "$DIR/$name.part" "$FROM/$name"
    echo "$sum  $DIR/$name.part" | sha256sum -c - >/dev/null || {
      echo "search-model: $name is not the expected file" >&2
      rm -f "$DIR/$name.part"
      exit 1
    }
    mv "$DIR/$name.part" "$DIR/$name"
  fi
  echo "search-model: $name is there"
done <<'FILES'
f65d0f325faadc1e121c319e2faa41170d3fa07d8c89abd48ca5358d9a223de2 model.safetensors
e67e803f624fb4d67dea1c730d06e1067e1b14d830e2c2202569e3ef0f70bb50 tokenizer.json
FILES
