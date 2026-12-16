import { afterEach, describe, expect, it, vi } from "vite-plus/test";

import { ApiError, customFetch, setSessionTokenProvider } from "@/api/fetcher";
import { referenceRunSourceChecks, referenceStartLoads } from "@/api/generated";
import { runSourceChecks } from "@/api/sourceChecks";

const providerTestUrl = "https://provider.example.test";

afterEach(() => vi.unstubAllGlobals());

function fixture(response: Response) {
  const fetch = vi.fn().mockResolvedValue(response);
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

async function catchError(promise: Promise<unknown>): Promise<unknown> {
  try {
    await promise;
  } catch (error) {
    return error;
  }
  throw new Error("Expected the request to throw");
}

describe("customFetch", () => {
  it("returns the data, status, and headers for a 2xx JSON response", async () => {
    fixture(Response.json([{ code: "TX", name: "Texas" }]));
    const result = await customFetch<{ data: unknown; status: number; headers: Headers }>(
      "/api/v1/reference/states",
      { method: "GET" },
    );

    expect(result.data).toContainEqual({ code: "TX", name: "Texas" });
    expect(result.status).toBe(200);
    expect(result.headers.get("content-type")).toBe("application/json");
  });

  it("returns null data for a 204 response", async () => {
    fixture(new Response(null, { status: 204 }));
    const result = await customFetch<{ data: unknown; status: number }>(
      `${providerTestUrl}/no-content/`,
      { method: "GET" },
    );

    expect(result.status).toBe(204);
    expect(result.data).toBeNull();
  });

  it("throws ApiError with the status and error body for a JSON error", async () => {
    fixture(Response.json({ detail: [{ loc: ["body", "access_type"] }] }, { status: 422 }));
    const error = await catchError(
      customFetch("/api/v1/reference/sources/1", {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ access_type: "ftp" }),
      }),
    );

    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({
      method: "PATCH",
      url: "/api/v1/reference/sources/1",
      status: 422,
      message: "PATCH /api/v1/reference/sources/1 failed with status 422",
    });
    expect((error as ApiError).body).toMatchObject({
      detail: [expect.objectContaining({ loc: ["body", "access_type"] })],
    });
  });

  it("throws ApiError with the status and the text body for an error that is not JSON", async () => {
    fixture(new Response("503 service unavailable", { status: 503 }));
    const url = `${providerTestUrl}/unavailable/states.zip`;

    const error = await catchError(customFetch(url, { method: "GET" }));

    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 503 });
    expect((error as ApiError).body).toEqual(expect.stringContaining("503"));
  });

  it("throws ApiError with status 0 and the original error as its cause when no response arrives", async () => {
    // Nothing listens on port 9 (discard), so the connection is refused.
    const url = "http://127.0.0.1:9/states";

    const error = await catchError(customFetch(url, { method: "GET" }));

    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({
      status: 0,
      body: null,
      message: `GET ${url} failed before a response arrived`,
    });
    expect((error as ApiError).cause).toBeInstanceOf(TypeError);
  });

  it("rethrows the abort error unchanged when the request is cancelled", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new DOMException("Aborted", "AbortError")));
    const controller = new AbortController();
    controller.abort();

    const error = await catchError(
      customFetch("/api/v1/reference/states", { method: "GET", signal: controller.signal }),
    );

    expect(error).not.toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ name: "AbortError" });
  });

  it("sends the session token to Atlas and keeps it away from external URLs", async () => {
    const fetch = vi.fn().mockImplementation(() => Promise.resolve(Response.json([])));
    vi.stubGlobal("fetch", fetch);
    const clear = setSessionTokenProvider(async () => "fixture-token");
    try {
      await customFetch("/api/v1/reference/sources", {});
      await customFetch(providerTestUrl + "/api/catalog", {});
      const local = fetch.mock.calls[0]?.[1] as RequestInit;
      const external = fetch.mock.calls[1]?.[1] as RequestInit;
      expect(new Headers(local.headers).get("authorization")).toBe("Bearer fixture-token");
      expect(local.redirect).toBe("error");
      expect(new Headers(external.headers).has("authorization")).toBe(false);
    } finally {
      clear();
    }
  });
});

it("preserves repeated caller headers and caller precedence on JSON mutations", async () => {
  const fetch = fixture(Response.json([]));
  await referenceStartLoads([], {
    headers: [
      ["Accept", "application/json"],
      ["Accept", "text/plain"],
      ["content-type", "application/x-json"],
    ],
  });
  const headers = new Headers((fetch.mock.calls[0][1] as RequestInit).headers);
  expect(headers.get("accept")).toBe("application/json, text/plain");
  expect(headers.get("content-type")).toBe("application/x-json");
});

it("leaves streaming responses readable by the caller", async () => {
  const response = new Response('{"stage":"checking"}\n{"stage":"done"}\n', {
    headers: { "content-type": "application/x-ndjson" },
  });
  fixture(response);
  expect(await referenceRunSourceChecks()).toMatchObject({ stream: response });
  expect(response.bodyUsed).toBe(false);
});

it("retains response status when reading a body fails", async () => {
  const response = new Response(null, { status: 409 });
  const cause = new Error("stream interrupted");
  vi.spyOn(response, "text").mockRejectedValue(cause);
  fixture(response);
  const error = await catchError(customFetch("/api/v1/reference/sources/1", {}));
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ status: 409, cause, body: null });
});

it("rethrows aborted body reads unchanged", async () => {
  const response = new Response(null, { status: 409 });
  const cause = new DOMException("aborted", "AbortError");
  vi.spyOn(response, "text").mockRejectedValue(cause);
  fixture(response);
  expect(await catchError(customFetch("/api/v1/reference/sources/1", {}))).toBe(cause);
});

it("delivers source-check progress and completion as separate events", async () => {
  fixture(
    new Response('{"stage":"checking"}\n{"stage":"done"}\n', {
      headers: { "content-type": "application/x-ndjson; charset=utf-8" },
    }),
  );
  const progress = vi.fn();
  await runSourceChecks(new AbortController().signal, progress);
  expect(progress.mock.calls).toEqual([[{ stage: "checking" }], [{ stage: "done" }]]);
});

it("does not resolve or forward credentials for non-API destinations", async () => {
  const fetch = vi.fn().mockImplementation(() => Promise.resolve(Response.json([])));
  vi.stubGlobal("fetch", fetch);
  const token = vi.fn(async () => "fixture-token");
  const clear = setSessionTokenProvider(token);
  try {
    for (const url of ["/admin", "/api/../admin", "//provider.example.test/api/catalog"]) {
      await customFetch(url, { headers: { Authorization: "Bearer stale" } });
    }
    expect(token).not.toHaveBeenCalled();
    for (const [, options] of fetch.mock.calls) {
      expect(new Headers(options.headers).has("authorization")).toBe(false);
    }
  } finally {
    clear();
  }
});

it("checks the effective browser URL even when the document has a cross-origin base", async () => {
  const base = document.createElement("base");
  base.href = providerTestUrl;
  document.head.append(base);
  const fetch = fixture(Response.json([]));
  const token = vi.fn(async () => "fixture-token");
  const clear = setSessionTokenProvider(token);
  try {
    await customFetch("/api/v1/reference/layers", {});
    expect(token).not.toHaveBeenCalled();
    expect(new Headers(fetch.mock.calls[0][1].headers).has("authorization")).toBe(false);
  } finally {
    clear();
    base.remove();
  }
});

it("does not dispatch an old credential after a session changes during token acquisition", async () => {
  const fetch = fixture(Response.json([]));
  let finish!: (value: string) => void;
  const pending = new Promise<string>((resolve) => {
    finish = resolve;
  });
  const clear = setSessionTokenProvider(() => pending);
  const request = customFetch("/api/v1/reference/layers", {});
  clear();
  finish("stale-token");
  await expect(request).rejects.toMatchObject({ status: 0, cause: { name: "AbortError" } });
  expect(fetch).not.toHaveBeenCalled();
});

it("aborts authenticated requests on session cleanup and rejects redirect overrides", async () => {
  const fetch = fixture(Response.json([]));
  const clear = setSessionTokenProvider(async () => "fixture-token");
  try {
    await customFetch("/api/v1/reference/layers", { redirect: "follow" });
  } finally {
    clear();
  }
  const options = fetch.mock.calls[0][1] as RequestInit;
  expect(options.redirect).toBe("error");
  expect(options.signal?.aborted).toBe(true);
});

it("disallows redirects for caller-supplied API authorization too", async () => {
  const fetch = fixture(Response.json([]));
  await customFetch("/api/v1/reference/layers", {
    headers: { Authorization: "Bearer fixture-token" },
    redirect: "follow",
  });
  expect(fetch.mock.calls[0][1].redirect).toBe("error");
});

it("preserves the caller's cancellation during session token acquisition", async () => {
  const fetch = fixture(Response.json([]));
  const clear = setSessionTokenProvider(async () => "fixture-token");
  const controller = new AbortController();
  try {
    const request = customFetch("/api/v1/reference/layers", { signal: controller.signal });
    controller.abort();
    await expect(request).rejects.toMatchObject({ name: "AbortError" });
    expect(fetch).not.toHaveBeenCalled();
  } finally {
    clear();
  }
});

it.each([401, 403])(
  "keeps status %i when session cleanup interrupts a pending response body",
  async (status) => {
    const clear = setSessionTokenProvider(
      async () => "fixture-token",
      () => clear(),
    );
    vi.stubGlobal("fetch", async (_url: string, options: RequestInit) => {
      const body = new ReadableStream({
        start(controller) {
          options.signal?.addEventListener(
            "abort",
            () => controller.error(new DOMException("session ended", "AbortError")),
            { once: true },
          );
        },
      });
      return new Response(body, { status });
    });
    try {
      const error = await catchError(customFetch("/api/v1/reference/layers", {}));
      expect(error).toBeInstanceOf(ApiError);
      expect(error).toMatchObject({ status, body: null });
    } finally {
      clear();
    }
  },
);
