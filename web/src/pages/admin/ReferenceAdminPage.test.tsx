import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vite-plus/test";

import { renderRoute } from "@/test/render";

vi.mock("@/auth/AdminSession", () => ({
  AdminSession: ({ children }: { children: ReactNode }) => children,
}));

afterEach(() => vi.unstubAllGlobals());

it("shows failed source-check queries", async () => {
  vi.stubGlobal("fetch", async (url: string) =>
    url.endsWith("/checks") ? new Response(null, { status: 503 }) : Response.json([]),
  );
  renderRoute("/admin/reference/sources");
  expect(await screen.findByText(/could not load source updates/i)).toBeInTheDocument();
});

const layer = {
  name: "hydro.wetlands",
  title: "Wetlands",
  group: "Water",
  has_federal_source: true,
};
const load = { id: 12, layer: layer.name, state: "TX", federal_only: false };

function renderLoads(initial: string | null) {
  let status = initial;
  vi.stubGlobal("fetch", async (url: string, options: RequestInit) => {
    if (url.endsWith("/states")) return Response.json([{ code: "TX", name: "Texas" }]);
    if (url.endsWith("/layers")) return Response.json([layer]);
    if (url.endsWith("/loads")) {
      if (options.method === "POST") {
        status = "queued";
        throw new TypeError("connection interrupted");
      }
      return Response.json(status ? [{ ...load, status }] : []);
    }
    throw new Error("Unexpected request");
  });
  renderRoute("/admin/reference/");
}

it("keeps reconciling loads visible without offering cancellation", async () => {
  renderLoads("reconciling");
  expect(await screen.findByText(/reconciling/i)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /cancel/i })).not.toBeInTheDocument();
});

it("refreshes active loads when the start response is lost", async () => {
  renderLoads(null);
  const user = userEvent.setup();
  await user.click(await screen.findByPlaceholderText(/State name or code/));
  await user.click(await screen.findByText("Texas (TX)"));
  await user.click(await screen.findByRole("button", { name: "Select all" }));
  await user.click(screen.getByRole("button", { name: "Load" }));
  expect(await screen.findByRole("button", { name: "Cancel all" })).toBeInTheDocument();
});

const observation = {
  layer: layer.name,
  state: "TX",
  checked_at: "2026-02-02T12:00:00Z",
  last_pulled: "2026-02-01T12:00:00Z",
};

function renderChecks(currentUpdate: boolean) {
  const queued = vi.fn();
  vi.stubGlobal("fetch", async (url: string, options: RequestInit) => {
    if (url.endsWith("/checks")) {
      return Response.json({
        checked_count: 1,
        unchecked_count: 0,
        updates: currentUpdate
          ? [{ ...observation, federal_only: false, error: null, publication_id: "123" }]
          : [],
        mode_history: [
          { ...observation, federal_only: true, version_state: "changed" },
          { ...observation, federal_only: false, version_state: "unchanged" },
        ],
      });
    }
    if (url.endsWith("/loads") && options.method === "POST") queued(options.body);
    return Response.json([]);
  });
  renderRoute("/admin/reference/sources");
  return queued;
}

it("shows verified outcomes for both modes without offering historical loads", async () => {
  renderChecks(false);
  const user = userEvent.setup();
  await user.click(await screen.findByText(/latest verified checks by load mode/i));
  expect(screen.getByRole("row", { name: /wetlands TX Federal only Changed/i })).toBeVisible();
  expect(screen.getByRole("row", { name: /wetlands TX Standard Unchanged/i })).toBeVisible();
  expect(screen.queryByRole("button", { name: "Load available updates" })).not.toBeInTheDocument();
});

it("queues only the current update when another load mode changed historically", async () => {
  const queued = renderChecks(true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Load available updates" }));
  expect(await screen.findByText("View queued loads")).toBeInTheDocument();
  expect(queued).toHaveBeenCalledExactlyOnceWith(
    JSON.stringify([
      { layer: layer.name, state: "TX", federal_only: false, expected_publication_id: "123" },
    ]),
  );
});
