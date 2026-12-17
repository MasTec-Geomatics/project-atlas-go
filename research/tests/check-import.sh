#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export RESEARCH_EXPORT="$PWD/exports/atlas-sources"
overlay=$(mktemp)
trap 'rm -f "$overlay"' EXIT
python3 - >"$overlay" <<'PY'
import json
from pathlib import Path
src = Path('tests/import_test.go.txt').resolve()
dst = Path('../api/internal/httpapi/research_test.go').resolve()
print(json.dumps({'Replace': {str(dst): str(src)}}))
PY
cd ../api
go test -overlay="$overlay" -count=1 -v ./internal/httpapi -run '^TestAtlasResearchImport$'
