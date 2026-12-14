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
