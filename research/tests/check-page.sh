#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../web"
# Run the actual page parser with the installed web dependency.
{
    echo 'import { z } from "zod";'
    sed -n '/^const text = /,/^const catalog = /p' src/pages/admin/SourceTransfer.tsx
    cat <<'JS'
const files = [...new Bun.Glob("../research/exports/atlas-sources/*.json").scanSync(".")];
if (!files.length) throw new Error("No source files");
files.push("../research/federal/corrections.json", "../research/states/tx/corrections.json");
files.push("../research/states/tx/alternatives.json");
for (const path of files) {
  const rows = catalog.parse(await Bun.file(path).json());
  console.log(path, rows.length);
}
JS
} | bun --no-install -
