import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vite-plus/test";

import type { SourceRead } from "@/api/generated";
import { render, renderRoute } from "@/test/render";

import { SourceEditor } from "./SourceEditor";

vi.mock("@/auth/AdminSession", () => ({
  AdminSession: ({ children }: { children: ReactNode }) => children,
}));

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
  const clip = screen.getByRole("checkbox", { name: "Clip to the state boundary" });
  expect(clip).toBeChecked();
  expect(clip).toBeDisabled();
  await user.type(screen.getByLabelText("State"), "TX");
  expect(clip).toBeEnabled();
  expect(clip).not.toBeChecked();
  await user.clear(screen.getByLabelText("State"));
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
    clip_to_state: true,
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

it("shows heavy scheduling for each source and updates it for future loads", async () => {
  const user = userEvent.setup();
  const heavy = { ...source, id: 43, state: "AK", is_heavy: true, is_enabled: false };
  const save = vi.fn();
  vi.stubGlobal("fetch", async (url: string, options: RequestInit) => {
    if (url.endsWith("/states")) return Response.json([{ code: "AK", name: "Alaska" }]);
    if (url.endsWith("/checks")) return Response.json({ updates: [], mode_history: [] });
    if (options.method === "PATCH") {
      save(url, JSON.parse(typeof options.body === "string" ? options.body : "null"));
      return Response.json({ ...heavy, is_heavy: false });
    }
    return Response.json([source, heavy]);
  });

  renderRoute("/admin/reference/sources");
  await screen.findByText("Federal");
  expect(screen.getByRole("columnheader", { name: "Heavy" })).toBeVisible();
  expect(screen.getByRole("row", { name: /Federal .* GPKG Yes No Edit/ })).toBeVisible();
  const row = screen.getByRole("row", { name: /AK .* GPKG No Yes Edit/ });
  await user.click(within(row).getByRole("button", { name: "Edit" }));
  const toggle = await screen.findByRole("checkbox", { name: "Heavy" });
  expect(toggle).toBeChecked();
  expect(screen.getByText(/limit on concurrent heavy loads/i)).toBeVisible();
  await user.click(toggle);
  await user.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() =>
    expect(save).toHaveBeenCalledExactlyOnceWith(
      "/api/v1/reference/sources/43",
      expect.objectContaining({ is_heavy: false, revision_id: heavy.revision_id }),
    ),
  );
});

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

const discovered = {
  stage: "done",
  result: {
    format: "GPKG",
    layers: [
      { name: "wet001", fields: ["WET_ID", "Area"] },
      { name: "dry001", fields: ["DRY_ID"] },
    ],
  },
};

function streamed(event: unknown) {
  return new Response(JSON.stringify(event) + "\n", {
    headers: { "Content-Type": "application/x-ndjson" },
  });
}

function openEditor(draft: SourceRead | null) {
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <SourceEditor source={draft} close={vi.fn()} />
    </QueryClientProvider>,
  );
}

it("checks a federal draft with a sample state and saves the selected layer without changing coverage", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(streamed(discovered))
    .mockResolvedValueOnce(Response.json({}));
  vi.stubGlobal("fetch", fetch);
  openEditor(null);
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("Layer"), source.layer);
  await user.type(screen.getByLabelText("Provider URL"), source.download_url);
  const check = screen.getByRole("button", { name: "Check link" });
  expect(check).toBeDisabled();
  await user.type(screen.getByLabelText("Check with", { selector: "input" }), "tx");
  await user.click(check);
  expect(await screen.findByText("WET_ID, Area")).toBeInTheDocument();
  expect(fetch.mock.calls[0][0]).toBe("/api/v1/reference/sources/check");
  expect(JSON.parse(fetch.mock.calls[0][1].body)).toMatchObject({
    state: "TX",
    layer: source.layer,
  });
  expect(screen.getByLabelText("Format")).toHaveValue("GPKG");
  await user.click(screen.getByLabelText("Dataset layer", { selector: "input" }));
  await user.click(await screen.findByRole("option", { name: "dry001" }));
  expect(screen.getByText("DRY_ID")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(JSON.parse(fetch.mock.calls[1][1].body)).toMatchObject({
    state: null,
    source_layer: "dry001",
    format: "GPKG",
  });
});

it("retries an interrupted and failed share check and preserves the matching county templates", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(streamed({ stage: "reading" }))
    .mockResolvedValueOnce(streamed({ stage: "failed", error: "No matching files." }))
    .mockResolvedValueOnce(streamed(discovered));
  vi.stubGlobal("fetch", fetch);
  openEditor({
    ...source,
    state: "TX",
    access_type: "share",
    source_layer: "dry{county}",
    file_name: "area{county}.zip",
  });
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Check link" }));
  expect(await screen.findByText(/ended before completion/)).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Check link" }));
  expect(await screen.findByText("No matching files.")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Check link" }));
  expect(await screen.findByText("DRY_ID")).toBeInTheDocument();
  expect(screen.getByLabelText("Internal layer")).toHaveValue("dry{county}");
  expect(screen.getByLabelText("Filename or archive member")).toHaveValue("area{county}.zip");
  expect(JSON.parse(fetch.mock.calls[2][1].body)).toMatchObject({
    file_name: "area{county}.zip",
    state: "TX",
  });
});

it("streams progress and cancels active inspections on edit, cancel or drawer closure", async () => {
  const fetch = vi.fn().mockImplementation(
    async () =>
      new Response(
        new ReadableStream({
          start(controller) {
            controller.enqueue(
              new TextEncoder().encode(
                '{"stage":"downloading","progress_done":2,"progress_total":4}\n',
              ),
            );
          },
        }),
        { headers: { "Content-Type": "application/x-ndjson" } },
      ),
  );
  vi.stubGlobal("fetch", fetch);
  const view = openEditor({
    ...source,
    state: "TX",
    access_type: "service",
    format: "WFS",
    source_layer: "example:water",
  });
  const user = userEvent.setup();
  const run = async () => {
    await user.click(screen.getByRole("button", { name: "Check link" }));
    expect(await screen.findByText(/Downloading.*2 bytes of 4 bytes/)).toBeInTheDocument();
    return fetch.mock.lastCall?.[1].signal as AbortSignal;
  };
  const first = await run();
  expect(JSON.parse(fetch.mock.calls[0][1].body)).toMatchObject({
    format: "WFS",
    source_layer: "example:water",
  });
  await user.type(screen.getByLabelText("Provider URL"), "x");
  expect(first.aborted).toBe(true);
  expect(screen.queryByText(/Downloading/)).toBeNull();
  const second = await run();
  await user.click(screen.getByRole("button", { name: "Cancel check" }));
  expect(second.aborted).toBe(true);
  const third = await run();
  view.unmount();
  expect(third.aborted).toBe(true);
});

it("discards a delayed result after an edit and drops discovered defaults when the URL changes", async () => {
  let resolve!: (response: Response) => void;
  const late = new Promise<Response>((done) => {
    resolve = done;
  });
  const response = streamed({
    stage: "done",
    result: { format: "GeoJSON", layers: [{ name: "obsolete", fields: [] }] },
  });
  const fetch = vi.fn().mockReturnValueOnce(late).mockResolvedValueOnce(streamed(discovered));
  vi.stubGlobal("fetch", fetch);
  openEditor({ ...source, state: "TX", format: "OSM" });
  const user = userEvent.setup();
  const url = screen.getByLabelText("Provider URL");
  await user.click(screen.getByRole("button", { name: "Check link" }));
  await user.type(url, "x");
  await user.click(screen.getByRole("button", { name: "Check link" }));
  await screen.findByText("WET_ID, Area");
  resolve(response);
  await waitFor(() => expect(response.bodyUsed).toBe(true));
  expect(screen.getByLabelText("Format")).toHaveValue("GPKG");
  expect(screen.getByLabelText("Internal layer")).toHaveValue("wet001");
  await user.type(screen.getByLabelText("License"), "public");
  expect(screen.getByText("WET_ID, Area")).toBeInTheDocument();
  await user.type(url, "y");
  expect(screen.queryByText("WET_ID, Area")).toBeNull();
  expect(screen.getByLabelText("Internal layer")).toHaveValue("");
  expect(screen.getByLabelText("Format")).toHaveValue("OSM");
  expect(screen.getByLabelText("License")).toHaveValue("public");
});

it("keeps a differently cased file layer and displays its matching fields", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(streamed(discovered)));
  openEditor({ ...source, state: "TX", source_layer: "DRY001" });
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Check link" }));
  await screen.findByText(/Found GPKG/);
  expect(screen.getByLabelText("Internal layer")).toHaveValue("DRY001");
  expect(screen.getByText("DRY_ID")).toBeVisible();
});

it("lets a maintainer explicitly replace a layer missing from the sample before saving", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(streamed(discovered))
    .mockResolvedValueOnce(Response.json({}));
  vi.stubGlobal("fetch", fetch);
  openEditor({ ...source, state: "TX", source_layer: "retired" });
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Check link" }));
  await screen.findByText(/Found GPKG/);
  expect(screen.getByLabelText("Internal layer")).toHaveValue("retired");
  expect(screen.getByText(/Check the internal layer/)).toBeVisible();
  await user.click(screen.getByLabelText("Dataset layer", { selector: "input" }));
  await user.click(await screen.findByRole("option", { name: "wet001" }));
  expect(screen.getByLabelText("Internal layer")).toHaveValue("wet001");
  await user.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(fetch.mock.calls[1][1].method).toBe("PATCH");
  expect(JSON.parse(fetch.mock.calls[1][1].body)).toMatchObject({
    revision_id: source.revision_id,
    source_layer: "wet001",
    format: "GPKG",
  });
});

it("keeps a manual layer override while discarding a discovered format after the sample changes", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(streamed(discovered)));
  openEditor({ ...source, format: "OSM" });
  const user = userEvent.setup();
  const sample = screen.getByLabelText("Check with", { selector: "input" });
  await user.type(sample, "tx");
  await user.click(screen.getByRole("button", { name: "Check link" }));
  await screen.findByText("WET_ID, Area");
  const layer = screen.getByLabelText("Internal layer");
  await user.clear(layer);
  await user.type(layer, "custom");
  await user.clear(sample);
  expect(layer).toHaveValue("custom");
  expect(screen.getByLabelText("Format")).toHaveValue("OSM");
});

it("retains explicit dropdown choices after changing the format and sample state", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(streamed(discovered)));
  openEditor(source);
  const user = userEvent.setup();
  const sample = screen.getByLabelText("Check with", { selector: "input" });
  await user.type(sample, "tx");
  await user.click(screen.getByRole("button", { name: "Check link" }));
  await user.click(await screen.findByLabelText("Dataset layer", { selector: "input" }));
  await user.click(await screen.findByRole("option", { name: "dry001" }));
  await user.clear(screen.getByLabelText("Format"));
  await user.type(screen.getByLabelText("Format"), "OpenFileGDB");
  await user.clear(sample);
  expect(screen.getByLabelText("Internal layer")).toHaveValue("dry001");
  expect(screen.getByLabelText("Format")).toHaveValue("OpenFileGDB");
  await user.type(screen.getByLabelText("Provider URL"), "x");
  expect(screen.getByLabelText("Internal layer")).toHaveValue("");
  expect(screen.getByLabelText("Format")).toHaveValue("OpenFileGDB");
});
