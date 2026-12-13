import { afterEach, describe, expect, it, vi } from "vite-plus/test";

import { ApiError, customFetch, setSessionTokenProvider } from "@/api/fetcher";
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
