#!/usr/bin/env bash
# lint.sh — shellcheck the tracked .sh and .bash files and orca/bin, vet and
# gofmt the Go code, and check that bin/ is built from it.
#
#   mise run lint    (or scripts/lint.sh with mise.toml's tools on PATH)
#
# Exit status: 0 clean, non-zero at the first check that fails.
set -euo pipefail
cd "$(dirname "$0")/.."
git ls-files -z '*.sh' '*.bash' 'orca/bin/*' | xargs -0 shellcheck -S warning
go vet ./...
unformatted="$(gofmt -l cmd internal)"
[ -z "$unformatted" ] || { echo "run gofmt -w on:" >&2; echo "$unformatted" >&2; exit 1; }
scripts/build-bin.sh
git diff --exit-code --stat -- bin/
