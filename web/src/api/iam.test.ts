import { expect, expectTypeOf, it, vi } from "vite-plus/test";

import { setSessionTokenProvider } from "@/api/fetcher";
import {
  iAMChangeEmployee,
  iAMChangeDatabase,
  iAMDatabaseCredential,
  iAMChangeRole,
  iAMListAudit,
  iAMProveEnrollment,
} from "@/api/generated";

it("sends assignment instances and proof as separate authenticated, idempotent commands", async () => {
  const fetch = vi.fn().mockImplementation(() => Promise.resolve(Response.json({})));
  vi.stubGlobal("fetch", fetch);
  const clear = setSessionTokenProvider(async () => "fixture-only");
  try {
    const revoke = {
      action: "revoke_role",
      role_id: "9007199254740993",
      user_id: "9223372036854775807",
      version: "9007199254740995",
      assignment_id: "17089c0c-4d94-4e3a-8bbf-491234d2171b",
    } as const;
    const proof = { enrollment_id: "1ac41358-f07e-46eb-a65c-662303aeefa3" };
    await iAMChangeRole(revoke, { "Idempotency-Key": "revoke" });
    await iAMProveEnrollment(proof, { "Idempotency-Key": "prove" });
    const change = { action: "disable", user_id: revoke.user_id, version: revoke.version } as const;
    const rotate = { action: "rotate", version: revoke.version, password: "fixture" } as const;
    await iAMChangeDatabase(change, { "Idempotency-Key": "disable" });
    await iAMDatabaseCredential(rotate, { "Idempotency-Key": "rotate" });
    expect(fetch).toHaveBeenCalledTimes(4);
    for (const [index, path, key, body] of [
      [0, "roles", "revoke", revoke],
      [1, "enrollments/prove", "prove", proof],
      [2, "database", "disable", change],
      [3, "database/credential", "rotate", rotate],
    ] as const) {
      const [url, init] = fetch.mock.calls[index] as [string, RequestInit];
      expect(url).toBe(new URL("/api/v1/iam/" + path, document.baseURI).href);
      expect(init.method).toBe("POST");
      const headers = new Headers(init.headers);
      expect(headers.get("authorization")).toBe("Bearer fixture-only");
      expect(headers.get("idempotency-key")).toBe(key);
      expect(init.body).toBe(JSON.stringify(body));
    }
  } finally {
    clear();
    vi.unstubAllGlobals();
  }
});

it("rejects conflicts and resolves only successful role commands", async () => {
  vi.stubGlobal("fetch", async () => Response.json({}, { status: 409 }));
  try {
    const command = iAMChangeRole(
      { action: "create_role", name: "fixture" },
      { "Idempotency-Key": "conflict" },
    );
    expectTypeOf<Awaited<typeof command>["status"]>().toEqualTypeOf<200>();
    await expect(command).rejects.toMatchObject({ name: "ApiError", status: 409 });
  } finally {
    vi.unstubAllGlobals();
  }
});

it("keeps explicit idempotency keys ahead of shared headers on every IAM command", async () => {
  const fetch = vi.fn().mockImplementation(() => Promise.resolve(Response.json({})));
  vi.stubGlobal("fetch", fetch);
  try {
    const stale = { "idempotency-key": "first", Accept: "application/json" };
    const explicit = { "Idempotency-Key": "second" };
    await iAMChangeEmployee({ action: "deactivate", user_id: "1", version: "2" }, explicit, {
      headers: stale,
    });
    await iAMChangeRole({ action: "create_role", name: "fixture" }, explicit, {
      headers: new Headers(stale),
    });
    await iAMProveEnrollment({ enrollment_id: "1ac41358-f07e-46eb-a65c-662303aeefa3" }, explicit, {
      headers: Object.entries(stale),
    });
    expect(fetch).toHaveBeenCalledTimes(3);
    for (const [, init] of fetch.mock.calls) {
      const headers = new Headers(init.headers);
      expect(headers.get("Idempotency-Key")).toBe("second");
      expect(headers.get("Accept")).toBe("application/json");
    }
    expect(stale["idempotency-key"]).toBe("first");
  } finally {
    vi.unstubAllGlobals();
  }
});

it("returns the exact last audit ID to the server as the exclusive cursor", async () => {
  const id = "9007199254740993";
  const fetch = vi.fn().mockImplementation(() => Promise.resolve(Response.json([{ id }])));
  vi.stubGlobal("fetch", fetch);
  try {
    const { data } = await iAMListAudit();
    expectTypeOf(data[0].id).toEqualTypeOf<string>();
    await iAMListAudit({ before: data[0].id });
    expect(fetch.mock.calls[1][0]).toBe("/api/v1/iam/audit?before=" + id);
  } finally {
    vi.unstubAllGlobals();
  }
});
