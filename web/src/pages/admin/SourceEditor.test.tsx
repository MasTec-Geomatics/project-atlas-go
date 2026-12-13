import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vite-plus/test";

import { render } from "@/test/render";

import { SourceEditor } from "./SourceEditor";

afterEach(() => vi.unstubAllGlobals());

it("creates a configured source and refreshes the catalog after save", async () => {
  const fetch = vi.fn().mockResolvedValue(Response.json({}, { status: 201 }));
  vi.stubGlobal("fetch", fetch);
  const query = new QueryClient();
  const close = vi.fn();
  render(
    <QueryClientProvider client={query}>
      <SourceEditor source={null} close={close} />
    </QueryClientProvider>,
  );
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("Layer"), "hydro.wetlands");
  await user.type(screen.getByLabelText("Provider URL"), "https://data.example.org/features.gpkg");
  await user.type(screen.getByLabelText("Format"), "GPKG");
  await user.click(screen.getByLabelText("Attribute filters"));
  await user.paste('{"STATEFP": ["48"]}');
  await user.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(close).toHaveBeenCalledOnce());
  const options = fetch.mock.calls[0]?.[1] as RequestInit;
  expect(fetch.mock.calls[0]?.[0]).toBe("/api/v1/reference/sources");
  expect(options.method).toBe("POST");
  expect(JSON.parse(typeof options.body === "string" ? options.body : "null")).toMatchObject({
    layer: "hydro.wetlands",
    state: null,
    access_type: "file",
    format: "GPKG",
    is_enabled: true,
    keep: { STATEFP: ["48"] },
  });
});
