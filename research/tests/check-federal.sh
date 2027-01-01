#!/usr/bin/env bash
# By default verify submission offline. Live verification downloads all federal datasets.
set -euo pipefail
cd "$(dirname "$0")/.."
export FEDERAL_LIVE=false
timeout=6m
case "$*" in
  ""|--all-states) ;;
  "--live --all-states")
    export FEDERAL_LIVE=true
    timeout=0
    ;;
  *) echo "usage: $0 [--live] --all-states" >&2; exit 2 ;;
esac
overlay=$(mktemp)
trap 'rm -f "$overlay"' EXIT
export RESEARCH_ROOT="$PWD"
python3 - >"$overlay" <<'PY'
import json
from pathlib import Path
src = Path('tests/federal_batch_test.go.txt').resolve()
dst = Path('../api/internal/httpapi/federal_batch_test.go').resolve()
print(json.dumps({'Replace': {str(dst): str(src)}}))
PY
cd ../api
go test -timeout="$timeout" -p 1 -overlay="$overlay" -count=1 -v ./internal/httpapi -run '^TestFederalAllStatesBatch$'
