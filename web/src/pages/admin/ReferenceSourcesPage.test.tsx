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
    layer: "roads",
    state: "TX",
    format: "WFS",
    download_url: "https://a.test",
    is_enabled: true,
    is_heavy: false,
  },
  {
    id: 2,
    layer: "airports",
    state: "AK",
    format: "GPKG",
    download_url: "https://b.test",
    is_enabled: false,
    is_heavy: true,
  },
  {
    id: 3,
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
