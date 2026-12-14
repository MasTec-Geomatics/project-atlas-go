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

const source = {
  id: 42,
  revision_id: 71,
  layer: "hydro.wetlands",
  state: null,
  download_url: "https://data.example.org/features.gpkg",
  format: "GPKG",
  access_type: "file",
  source_layer: null,
  file_name: null,
  license: null,
  attribution: null,
  keep: null,
  clip_to_state: false,
  is_enabled: true,
  is_heavy: false,
  updated_at: "2026-05-01T00:00:00Z",
};

it("blocks edits when the source response lacks a revision", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const legacy = { ...source };
  Reflect.deleteProperty(legacy, "revision_id");
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SourceEditor source={legacy} close={vi.fn()} />
    </QueryClientProvider>,
  );
  await userEvent.click(screen.getByRole("button", { name: "Save source" }));
  expect(await screen.findByText(/revision unavailable/i)).toBeInTheDocument();
  expect(fetch).not.toHaveBeenCalled();
});

it("keeps the original revision and draft when another maintainer saves first", async () => {
  const fetch = vi.fn().mockResolvedValue(Response.json({}, { status: 409 }));
  vi.stubGlobal("fetch", fetch);
  const query = new QueryClient();
  const close = vi.fn();
  const editor = (revision: number) => (
    <QueryClientProvider client={query}>
      <SourceEditor source={{ ...source, revision_id: revision }} close={close} />
    </QueryClientProvider>
  );
  const { rerender } = render(editor(71));
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("License"), "draft");
  rerender(editor(72));
  await user.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  const options = fetch.mock.calls[0]?.[1] as RequestInit;
  expect(options.method).toBe("PATCH");
  expect(JSON.parse(typeof options.body === "string" ? options.body : "null")).toMatchObject({
    revision_id: 71,
    license: "draft",
  });
  expect(await screen.findByText(/reopen/i)).toBeInTheDocument();
  expect(screen.getByLabelText("License")).toHaveValue("draft");
  expect(close).not.toHaveBeenCalled();
});

it("refreshes source checks without closing another editor after a delayed save", async () => {
  let resolve!: (response: Response) => void;
  const promise = new Promise<Response>((complete) => {
    resolve = complete;
  });
  vi.stubGlobal("fetch", vi.fn().mockReturnValue(promise));
  const query = new QueryClient();
  const invalidate = vi.spyOn(query, "invalidateQueries");
  const close = vi.fn();
  const view = render(
    <QueryClientProvider client={query}>
      <SourceEditor source={source} close={close} />
    </QueryClientProvider>,
  );
  await userEvent.click(screen.getByRole("button", { name: "Save source" }));
  view.unmount();
  resolve(Response.json(source));
  await waitFor(() =>
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["/api/v1/reference/sources/checks"] }),
  );
  expect(close).not.toHaveBeenCalled();
});
