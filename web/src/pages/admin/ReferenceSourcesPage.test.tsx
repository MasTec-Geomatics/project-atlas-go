import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vite-plus/test";

import { renderRoute } from "@/test/render";

vi.mock("@/auth/AdminSession", () => ({
  AdminSession: ({ children }: { children: ReactNode }) => children,
}));

afterEach(() => vi.unstubAllGlobals());

const sources = [
  {
    id: 1,
    access_type: "file",
    layer: "roads",
    state: "TX",
    format: "WFS",
    download_url: "https://a.test",
    is_enabled: true,
    is_heavy: false,
  },
  {
    id: 2,
    access_type: "file",
    layer: "airports",
    state: "AK",
    format: "GPKG",
    download_url: "https://b.test",
    is_enabled: false,
    is_heavy: true,
  },
  {
    id: 3,
    access_type: "file",
    layer: "wetlands",
    state: null,
    format: "GPKG",
    download_url: "https://c.test",
    is_enabled: true,
    is_heavy: true,
  },
];

function openCatalog(rows = sources) {
  vi.stubGlobal("fetch", async (url: string) => {
    if (url.endsWith("/checks")) return Response.json({ updates: [], mode_history: [] });
    if (url.endsWith("/states"))
      return Response.json([
        { code: "TX", name: "Texas" },
        { code: "AK", name: "Alaska" },
      ]);
    return Response.json(rows);
  });
  renderRoute("/admin/reference/sources");
  return userEvent.setup();
}

function visibleLayers() {
  return screen
    .getAllByRole("row")
    .slice(1)
    .map((row) => within(row).getAllByRole("cell")[0]?.textContent);
}

it("sorts every data column in both directions using the displayed values", async () => {
  const user = openCatalog();
  await screen.findByText("wetlands");
  const orders = [
    ["Layer", ["airports", "roads", "wetlands"], ["wetlands", "roads", "airports"]],
    ["State", ["airports", "wetlands", "roads"], ["roads", "wetlands", "airports"]],
    ["Source", ["roads", "airports", "wetlands"], ["wetlands", "airports", "roads"]],
    ["Format", ["airports", "wetlands", "roads"], ["roads", "airports", "wetlands"]],
    ["Enabled", ["airports", "roads", "wetlands"], ["roads", "wetlands", "airports"]],
    ["Heavy", ["roads", "airports", "wetlands"], ["airports", "wetlands", "roads"]],
  ] as const;
  for (const [name, ascending, descending] of orders) {
    const header = screen.getByRole("columnheader", { name });
    const sort = within(header).getByRole("button");
    await user.click(sort);
    expect(header).toHaveAttribute("aria-sort", "ascending");
    expect(visibleLayers()).toEqual(ascending);
    await user.click(sort);
    expect(header).toHaveAttribute("aria-sort", "descending");
    expect(visibleLayers()).toEqual(descending);
  }
});

it("shows only the selected state and federal sources and preserves sorting when cleared", async () => {
  const user = openCatalog();
  await user.click(await screen.findByRole("button", { name: "Layer" }));
  await user.click(screen.getByLabelText("Filter by state", { selector: "input" }));
  await user.click(await screen.findByText("Texas (TX)"));
  expect(visibleLayers()).toEqual(["roads", "wetlands"]);
  await user.click(screen.getByRole("button", { name: "Clear state filter" }));
  expect(visibleLayers()).toEqual(["airports", "roads", "wetlands"]);
});

it("explains an empty filtered catalog separately from unconfigured sources", async () => {
  const user = openCatalog(sources.filter((source) => source.state === "AK"));
  await screen.findByText("airports");
  await user.click(screen.getByLabelText("Filter by state", { selector: "input" }));
  await user.click(await screen.findByText("Texas (TX)"));
  expect(screen.getByText(/no sources match/i)).toBeVisible();
  expect(screen.queryByText("airports")).not.toBeInTheDocument();
});

const definition = {
  layer: "hydro.wetlands",
  download_url: "https://provider.test/water.gpkg",
  access_type: "file",
  format: "GPKG",
  is_heavy: true,
};

it("previews an uploaded catalog, rechecks removed conflicts and only writes on confirmation", async () => {
  const calls: unknown[] = [];
  let reads = 0;
  const same = { ...definition, state: "TX" };
  const changed = { ...definition, is_heavy: false };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    if (init.method === "POST") {
      if (typeof init.body !== "string") throw new Error("Expected JSON request");
      calls.push(JSON.parse(init.body));
      return Response.json({
        results:
          calls.length === 1
            ? ["new", "conflict", "unchanged"]
            : calls.length === 2
              ? ["new", "unchanged"]
              : ["new"],
        applied: calls.length === 3,
      });
    }
    if (url.endsWith("/sources")) reads++;
    if (url.endsWith("/checks")) return Response.json({ updates: [], mode_history: [] });
    return Response.json([]);
  });
  renderRoute("/admin/reference/sources");
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Import sources" }));
  const entries = [definition, changed, same];
  await user.upload(
    await screen.findByLabelText("Upload JSON"),
    new File([JSON.stringify(entries)], "catalog.json", { type: "application/json" }),
  );
  const preview = await screen.findByRole("button", { name: "Preview import" });
  await user.click(preview);
  await user.click(await screen.findByRole("button", { name: "Remove row 2" }));
  expect(screen.queryByRole("button", { name: "Confirm import" })).toBeNull();
  await user.click(preview);
  const confirm = await screen.findByRole("button", { name: "Confirm import" });
  expect(calls).toEqual([
    { sources: entries, apply: false },
    { sources: [definition, same], apply: false },
  ]);
  const before = reads;
  await user.click(confirm);
  expect(await screen.findByText(/Added 1 source. Skipped 1 unchanged/)).toBeVisible();
  expect(calls[2]).toEqual({ sources: [definition], apply: true });
  expect(reads).toBeGreaterThan(before);
});

it("allows inline JSON correction and invalidates a preview when the text changes", async () => {
  const user = openCatalog([]);
  await user.click(await screen.findByRole("button", { name: "Import sources" }));
  const field = await screen.findByLabelText("Source definitions");
  await user.click(field);
  await user.paste("broken");
  await user.click(screen.getByRole("button", { name: "Preview import" }));
  expect(await screen.findByText(/valid JSON array/i)).toBeVisible();
  await user.clear(field);
  await user.paste(JSON.stringify([definition]));
  vi.stubGlobal("fetch", async () => Response.json({ results: ["new"], applied: false }));
  await user.click(screen.getByRole("button", { name: "Preview import" }));
  expect(await screen.findByRole("button", { name: "Confirm import" })).toBeVisible();
  await user.clear(field);
  expect(screen.queryByRole("button", { name: "Confirm import" })).toBeNull();
});

it("exports only visible sources without database identifiers", async () => {
  const user = openCatalog();
  await screen.findByText("wetlands");
  await user.click(screen.getByLabelText("Filter by state", { selector: "input" }));
  await user.click(await screen.findByText("Texas (TX)"));
  expect(await exportVisible(user)).toEqual(
    sources.filter(({ state }) => state !== "AK").map(({ id: _id, ...source }) => source),
  );
});

async function exportVisible(user: ReturnType<typeof userEvent.setup>) {
  const download = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  const captured: Blob[] = [];
  class DownloadURL extends URL {
    static override createObjectURL(blob: Blob) {
      captured.push(blob);
      return "blob:catalog";
    }
    static override revokeObjectURL() {}
  }
  vi.stubGlobal("URL", DownloadURL);
  try {
    await user.click(screen.getByRole("button", { name: "Export visible" }));
    expect(download).toHaveBeenCalledOnce();
    const reader = new FileReader();
    const content = new Promise<string>((resolve, reject) => {
      reader.onload = () =>
        typeof reader.result === "string"
          ? resolve(reader.result)
          : reject(new Error("Expected JSON text"));
      reader.onerror = () => reject(reader.error);
    });
    reader.readAsText(captured[0]);
    return JSON.parse(await content) as unknown;
  } finally {
    download.mockRestore();
  }
}

async function recoverImport(saved: boolean, refreshFails = false) {
  let attempted = false;
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    if (init.method === "POST") {
      if (typeof init.body !== "string") throw new Error("Expected JSON request");
      if (JSON.parse(init.body).apply) {
        attempted = true;
        throw new TypeError("Confirmation interrupted");
      }
      return Response.json({ results: [attempted && saved ? "unchanged" : "new"], applied: false });
    }
    if (url.endsWith("/checks")) return Response.json({ updates: [], mode_history: [] });
    if (url.endsWith("/sources") && attempted && refreshFails)
      return new Response(null, { status: 503 });
    if (url.endsWith("/sources") && attempted && saved)
      return Response.json([{ ...definition, id: 4 }]);
    return Response.json([]);
  });
  renderRoute("/admin/reference/sources");
  const user = userEvent.setup();
  await screen.findByText(/No reference sources are configured/);
  await user.click(screen.getByRole("button", { name: "Import sources" }));
  await user.click(await screen.findByLabelText("Source definitions"));
  await user.paste(JSON.stringify([definition]));
  const preview = screen.getByRole("button", { name: "Preview import" });
  await user.click(preview);
  await user.click(await screen.findByRole("button", { name: "Confirm import" }));
  await screen.findByText(/Could not confirm the import/);
  expect(screen.queryByRole("button", { name: "Confirm import" })).toBeNull();
  await user.click(preview);
  return user;
}

it("refreshes the catalog and visible export when a lost confirmation previews as unchanged", async () => {
  const user = await recoverImport(true);
  await screen.findByText("unchanged");
  expect(screen.queryByRole("button", { name: "Confirm import" })).toBeNull();
  await user.keyboard("{Escape}");
  expect(screen.getByText(definition.layer)).toBeVisible();
  expect(await exportVisible(user)).toEqual([definition]);
});

it("requires reconciliation before retrying an uncertain import", async () => {
  const user = await recoverImport(false);
  const confirm = await screen.findByRole("button", { name: "Confirm import" });
  expect(confirm).toBeDisabled();
  await user.click(screen.getByRole("checkbox", { name: /reviewed the current catalog/i }));
  expect(confirm).toBeEnabled();
});

it("blocks a retry when the recovery preview cannot refresh the catalog", async () => {
  await recoverImport(false, true);
  expect(await screen.findByText(/Could not refresh the catalog/)).toBeVisible();
  expect(screen.queryByRole("button", { name: "Confirm import" })).toBeNull();
});
