import { focusManager } from "@tanstack/react-query";
import { act, screen, waitFor } from "@testing-library/react";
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

function renderChecks(currentUpdate: boolean, extraState = false) {
  const queued = vi.fn();
  vi.stubGlobal("fetch", async (url: string, options: RequestInit) => {
    if (url.endsWith("/states")) return Response.json([{ code: "TX", name: "Texas" }]);
    if (url.endsWith("/checks")) {
      return Response.json({
        checked_count: 1,
        unchecked_count: 0,
        updates: currentUpdate
          ? [
              { ...observation, federal_only: false, error: null, publication_id: "123" },
              ...(extraState
                ? [
                    {
                      ...observation,
                      state: "AK",
                      federal_only: true,
                      error: null,
                      publication_id: "124",
                    },
                  ]
                : []),
            ]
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

it("shows each running state and separates queued, failed and reconciling federal loads", async () => {
  const results = [
    {
      state: "AK",
      status: "running",
      stage: "downloading",
      progress_done: 2048,
      progress_total: null,
    },
    {
      state: "AL",
      status: "running",
      stage: "unzipping",
      progress_done: 1024,
      progress_total: 4096,
    },
    { state: "CA", status: "running", stage: "copying", progress_done: 60, progress_total: 100 },
    { state: "TX", status: "queued", error: "artifact_failure" },
    { state: "UT", status: "failed", error: "download_failed" },
    { state: "WA", status: "reconciling" },
    {
      state: "NM",
      status: "running",
      stage: "transforming",
      progress_done: 3072,
      progress_total: null,
    },
    { state: "WY", status: "canceled" },
    { state: "AZ", status: "succeeded", rows_loaded: 0 },
  ];
  let started = false;
  vi.stubGlobal("fetch", async (url: string, options: RequestInit) => {
    if (url.endsWith("/states")) {
      return Response.json(results.map(({ state }) => ({ code: state, name: state })));
    }
    if (url.endsWith("/layers")) return Response.json([layer]);
    if (url.endsWith("/loads")) {
      if (options.method === "POST") {
        started = true;
        return Response.json([], { status: 202 });
      }
      return Response.json(
        started
          ? results.map((result, id) => ({
              ...load,
              federal_only: true,
              id: id + 1,
              ...result,
            }))
          : [],
      );
    }
    throw new Error("Unexpected request");
  });
  renderRoute("/admin/reference/");
  const user = userEvent.setup();
  await user.click(await screen.findByPlaceholderText(/State name or code/));
  await user.click(await screen.findByText("All states (Federal only)"));
  await user.click(await screen.findByRole("button", { name: "Select all" }));
  await user.click(screen.getByRole("button", { name: "Load" }));

  expect(await screen.findByText("3 of 9 states done")).toBeVisible();
  expect(screen.getByText(/4 running.*1 queued.*1 failed.*1 canceled/)).toBeVisible();
  expect(screen.getByText(/AK.*Downloading: 2.0 KB$/)).toBeVisible();
  expect(screen.getByRole("progressbar", { name: /AK running/ })).not.toHaveAttribute(
    "aria-valuenow",
  );
  expect(screen.getByText(/AL.*Unzipping: 1.0 KB of 4.0 KB/)).toBeVisible();
  expect(screen.getByRole("progressbar", { name: /AL running/ })).toHaveAttribute(
    "aria-valuenow",
    "25",
  );
  expect(screen.getByText(/CA.*Copying data: 60%/)).toBeVisible();
  expect(screen.getByText(/NM.*Transforming: 3.0 KB/)).toBeVisible();
  expect(screen.getByText(/WA.*Reconciling/)).toBeVisible();
  expect(screen.getByText(/TX.*Retry queued.*Run #4.*artifact_failure/)).toBeVisible();
  expect(screen.getByText(/AZ.*No matching records.*prior data unchanged/)).toBeVisible();
  expect(screen.getByText(/UT.*Run #5.*download_failed/)).toBeVisible();
  await user.click(screen.getByRole("button", { name: /Cancel Wetlands for All states/ }));
  expect(await screen.findByText("Cancel 5 loads?")).toBeVisible();
});

it("shows a running state with no stage or counters as indeterminate", async () => {
  renderLoads("running");
  expect(await screen.findByText("Running")).toBeVisible();
  expect(screen.getByRole("progressbar", { name: /TX running/ })).not.toHaveAttribute(
    "aria-valuenow",
  );
});

function renderCoverage(active = false) {
  const submit = vi.fn();
  const local = { group: "Water", has_federal_source: false };
  const states = [
    { code: "TX", name: "Texas" },
    { code: "OK", name: "Oklahoma" },
  ];
  const layers = [
    { ...layer, state_codes: [] },
    { ...local, name: "hydro.rivers", title: "Rivers", state_codes: ["TX"] },
    { ...local, name: "hydro.springs", title: "Springs", state_codes: ["OK"] },
    { ...local, name: "hydro.lakes", title: "Lakes", state_codes: [] },
    { ...local, name: "hydro.legacy", title: "Legacy" },
  ];
  vi.stubGlobal("fetch", async (url: string, options: RequestInit) => {
    if (url.endsWith("/states")) return Response.json(states);
    if (url.endsWith("/layers")) return Response.json(layers);
    if (url.endsWith("/loads") && options.method === "POST") {
      submit(options.body);
      return Response.json([], { status: 202 });
    }
    if (url.endsWith("/loads")) {
      return Response.json(
        active
          ? [
              { ...load, status: "running", layer: "hydro.lakes" },
              { ...load, id: 13, status: "queued", state: "OK" },
            ]
          : [],
      );
    }
    throw new Error("Unexpected request");
  });
  renderRoute("/admin/reference/");
  const user = userEvent.setup();
  async function pick(label: string) {
    await user.click(await screen.findByPlaceholderText(/State name or code/));
    await user.click(await screen.findByText(label));
    await user.keyboard("{Escape}");
  }
  return { user, pick, submit, layers };
}

it("limits single and multi-state selection and submission to enabled sources", async () => {
  const { user, pick, submit } = renderCoverage();
  await pick("Texas (TX)");
  expect(screen.getByRole("checkbox", { name: "Load Wetlands for TX" })).toBeEnabled();
  expect(screen.getByRole("checkbox", { name: "Load Legacy for TX" })).toBeEnabled();
  expect(screen.queryByText("Springs")).not.toBeInTheDocument();
  expect(screen.queryByText("Lakes")).not.toBeInTheDocument();
  await pick("Oklahoma (OK)");
  expect(screen.queryByRole("checkbox", { name: "Load Rivers for OK" })).not.toBeInTheDocument();
  expect(screen.queryByRole("checkbox", { name: "Load Springs for TX" })).not.toBeInTheDocument();
  await user.click(screen.getByRole("checkbox", { name: "TX" }));
  expect(screen.getByText("3 loads selected")).toBeVisible();
  expect(screen.getByRole("checkbox", { name: "Rivers" })).toBeChecked();
  await user.click(screen.getByRole("checkbox", { name: "Springs" }));
  expect(screen.getByText("4 loads selected")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Select all" }));
  expect(screen.getByText("6 loads selected")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Load" }));
  expect(submit).toHaveBeenCalledExactlyOnceWith(
    JSON.stringify([
      { layer: "hydro.wetlands", state: "OK", federal_only: false },
      { layer: "hydro.springs", state: "OK", federal_only: false },
      { layer: "hydro.legacy", state: "OK", federal_only: false },
      { layer: "hydro.wetlands", state: "TX", federal_only: false },
      { layer: "hydro.rivers", state: "TX", federal_only: false },
      { layer: "hydro.legacy", state: "TX", federal_only: false },
    ]),
  );
});

it("drops stale state selections and includes only federal layers for All states", async () => {
  const { user, pick, submit } = renderCoverage();
  await pick("Texas (TX)");
  await user.click(screen.getByRole("button", { name: "Select all" }));
  await pick("All states (Federal only)");
  expect(screen.getByText("0 loads selected")).toBeVisible();
  expect(screen.queryByText("Rivers")).not.toBeInTheDocument();
  expect(screen.queryByText("Legacy")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Select all" }));
  await user.click(screen.getByRole("button", { name: "Load" }));
  expect(submit).toHaveBeenCalledExactlyOnceWith(
    JSON.stringify([
      { layer: "hydro.wetlands", state: "TX", federal_only: true },
      { layer: "hydro.wetlands", state: "OK", federal_only: true },
    ]),
  );
});

it("keeps active loads outside coverage and unpicked states visible under Other loads", async () => {
  const { user, pick } = renderCoverage(true);
  expect(await screen.findByRole("button", { name: "Cancel Wetlands for OK" })).toBeVisible();
  await pick("Texas (TX)");
  expect(screen.getByRole("table", { name: "Other loads" })).toBeVisible();
  expect(screen.getByRole("button", { name: "Cancel hydro.lakes for TX" })).toBeVisible();
  expect(screen.getByRole("button", { name: "Cancel hydro.wetlands for OK" })).toBeVisible();
  expect(screen.queryByText("Lakes")).not.toBeInTheDocument();
  expect(screen.queryByRole("checkbox", { name: "OK" })).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Select all" }));
  expect(screen.getByText("3 loads selected")).toBeVisible();
});

it("forgets a checked layer when a catalog refresh removes coverage", async () => {
  const { user, pick, layers } = renderCoverage();
  await pick("Texas (TX)");
  const checkbox = { name: "Load Rivers for TX" };
  await user.click(screen.getByRole("checkbox", checkbox));
  const rivers = layers.splice(1, 1);
  function refresh() {
    act(() => {
      focusManager.setFocused(false);
      focusManager.setFocused(true);
    });
  }
  try {
    refresh();
    await waitFor(() => expect(screen.queryByRole("checkbox", checkbox)).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Load" })).toBeDisabled();
    layers.push(...rivers);
    refresh();
    expect(await screen.findByRole("checkbox", checkbox)).not.toBeChecked();
  } finally {
    focusManager.setFocused(undefined);
  }
});

it("only queues visible state updates including when other states have federal updates", async () => {
  const queued = renderChecks(true, true);
  const user = userEvent.setup();
  await screen.findByText("AK");
  expect(screen.getByText(/loaded from federal sources only/i)).toBeVisible();
  await user.click(screen.getByLabelText("Filter by state", { selector: "input" }));
  await user.click(await screen.findByText("Texas (TX)"));
  expect(screen.queryByText("AK")).not.toBeInTheDocument();
  expect(screen.queryByText(/loaded from federal sources only/i)).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Load available updates" }));
  await screen.findByText("View queued loads");
  expect(queued).toHaveBeenCalledExactlyOnceWith(
    JSON.stringify([
      { layer: layer.name, state: "TX", federal_only: false, expected_publication_id: "123" },
    ]),
  );
});

it("tracks an interrupted update check and refreshes the summary after a successful retry", async () => {
  const stream = new TransformStream<Uint8Array, Uint8Array>();
  const writer = stream.writable.getWriter();
  let attempts = 0;
  vi.stubGlobal("fetch", async (url: string, options: RequestInit) => {
    if (!url.endsWith("/checks")) return Response.json([]);
    if (options.method === "POST") {
      attempts++;
      return new Response(
        attempts === 1 ? stream.readable : '{"stage":"done","checked":2,"total":2}\n',
        {
          headers: { "Content-Type": "application/x-ndjson" },
        },
      );
    }
    const completed = attempts === 2;
    return Response.json({
      checked_at: completed ? observation.checked_at : null,
      checked_count: completed ? 1 : 0,
      unchecked_count: completed ? 1 : 2,
      updates: [],
    });
  });
  renderRoute("/admin/reference/sources");
  const user = userEvent.setup();
  await screen.findByText(/not checked for updates yet/i);
  expect(screen.getByText(/service or share/i)).toBeVisible();
  expect(screen.queryByText(/found no updates/i)).not.toBeInTheDocument();
  const button = screen.getByRole("button", { name: "Check for updates" });
  await user.click(button);
  await writer.write(
    new TextEncoder().encode(
      '{"stage":"checking","checked":1,"total":2,"layer":"hydro.wetlands","state":"TX"}\n',
    ),
  );
  expect(await screen.findByText(/Checked 1 of 2 · hydro.wetlands · TX/)).toBeVisible();
  expect(screen.getByRole("progressbar", { name: "Check for updates progress" })).toHaveAttribute(
    "aria-valuenow",
    "50",
  );
  await writer.close();
  await screen.findByText(/stream ended before completion/i);
  expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  await user.click(button);
  await screen.findByText(/found no updates/i);
  expect(screen.getByText(/checks cover direct file downloads only/i)).toBeVisible();
  expect(screen.getByText(/1 checked · 1 unchecked/)).toBeVisible();
  expect(screen.queryByText(/stream ended before completion/i)).not.toBeInTheDocument();
});

it("distinguishes check failures from updates and never queues failed rows", async () => {
  vi.stubGlobal("fetch", async (url: string) =>
    url.endsWith("/checks")
      ? Response.json({
          checked_at: observation.checked_at,
          checked_count: 1,
          unchecked_count: 0,
          updates: [
            { ...observation, federal_only: true, publication_id: "123", error: "timeout" },
          ],
        })
      : Response.json([]),
  );
  renderRoute("/admin/reference/sources");
  expect(await screen.findByText(/could not check.*timeout/i)).toBeVisible();
  expect(screen.queryByText(/found no updates/i)).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Load available updates" })).not.toBeInTheDocument();
});

it("reconciles partial results when a check stream ends early and preserves federal-only refresh guards", async () => {
  let started = false;
  const queued = vi.fn();
  const summaries = vi.fn();
  let release!: () => void;
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  vi.stubGlobal("fetch", async (url: string, options: RequestInit) => {
    if (url.endsWith("/checks")) {
      if (options.method === "POST") {
        started = true;
        return new Response(
          '{"stage":"checking","checked":1,"total":2,"layer":"hydro.wetlands","state":"TX"}\n',
          {
            headers: { "Content-Type": "application/x-ndjson" },
          },
        );
      }
      summaries();
      if (started) await pending;
      return Response.json({
        checked_at: observation.checked_at,
        checked_count: 1,
        unchecked_count: 1,
        updates: started
          ? [{ ...observation, federal_only: true, publication_id: "235", error: null }]
          : [{ ...observation, federal_only: false, publication_id: "145", error: null }],
      });
    }
    if (url.endsWith("/loads") && options.method === "POST") queued(options.body);
    return Response.json([]);
  });
  renderRoute("/admin/reference/sources");
  const user = userEvent.setup();
  const load = await screen.findByRole("button", { name: "Load available updates" });
  await user.click(screen.getByRole("button", { name: "Check for updates" }));
  await screen.findByText(/stream ended before completion/i);
  expect(summaries).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Check for updates" })).toBeEnabled();
  expect(load).toBeDisabled();
  release();
  await waitFor(() => expect(load).toBeEnabled());
  await user.click(await screen.findByRole("button", { name: "Load available updates" }));
  expect(queued).toHaveBeenCalledExactlyOnceWith(
    JSON.stringify([
      { layer: layer.name, state: "TX", federal_only: true, expected_publication_id: "235" },
    ]),
  );
});
