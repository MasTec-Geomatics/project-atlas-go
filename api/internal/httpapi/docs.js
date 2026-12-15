"use strict";
const statusLine = document.querySelector("#status");
const filter = document.querySelector("#filter");
const entries = [];

function addEntry(section, label, definition, example) {
  const item = document.createElement("details");
  function append(tag, text) {
    const element = document.createElement(tag);
    element.textContent = text;
    item.append(element);
  }
  append("summary", label);
  if (example) {
    append("h3", "Example stream · application/x-ndjson");
    append("pre", example.map(event => JSON.stringify(event)).join("\n"));
  }
  append("pre", JSON.stringify(definition, null, 2));
  document.getElementById(section).append(item);
  entries.push({ item, key: label.toLowerCase() });
}

function search() {
  const query = filter.value.trim().toLowerCase();
  let matches = 0;
  for (const { item, key } of entries) {
    item.hidden = !key.includes(query);
    if (!item.hidden) matches++;
  }
  statusLine.textContent = matches + " matching entries";
}

async function load() {
  const response = await fetch("/openapi.json", { credentials: "omit" });
  if (!response.ok) throw new Error();
  const spec = await response.json();
  for (const [path, methods] of Object.entries(spec.paths)) {
    for (const [method, operation] of Object.entries(methods)) {
      if (!operation.operationId) continue;
      let example;
      if (operation.responses?.["200"]?.content?.["application/x-ndjson"]) {
        example = path.endsWith("/check") ? [
          { stage: "downloading", progress_done: 512, progress_total: 1024 },
          { stage: "reading" },
          { stage: "done", result: { format: "GPKG", layers: [{ name: "roads", fields: ["name"] }] } }
        ] : [
          { stage: "checking", checked: 1, total: 1, layer: "hydro.dams", state: "TX" },
          { stage: "done", checked: 1, total: 1 }
        ];
      }
      addEntry("operations", method.toUpperCase() + " " + path + " · " + operation.operationId, operation, example);
    }
  }
  for (const [name, schema] of Object.entries(spec.components.schemas)) {
    addEntry("schemas", name, schema);
  }
  filter.addEventListener("input", search);
  search();
}

load().catch(() => { statusLine.textContent = "Could not load the OpenAPI document."; });
