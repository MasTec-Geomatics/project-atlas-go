import { expect, expectTypeOf, it, vi } from "vite-plus/test";

import { setSessionTokenProvider } from "@/api/fetcher";
import { iAMChangeRole, iAMProveEnrollment } from "@/api/generated";

it("sends assignment instances and proof as separate authenticated, idempotent commands", async () => {
  const fetch = vi.fn().mockImplementation(() => Promise.resolve(Response.json({})));
  vi.stubGlobal("fetch", fetch);
  const clear = setSessionTokenProvider(async () => "fixture-only");
  try {
    const revoke = {
      action: "revoke_role",
      role_id: 3,
      user_id: 18,
      version: 2,
      assignment_id: "17089c0c-4d94-4e3a-8bbf-491234d2171b",
    } as const;
    const proof = { enrollment_id: "1ac41358-f07e-46eb-a65c-662303aeefa3" };
    await iAMChangeRole(revoke, { "Idempotency-Key": "revoke" });
    await iAMProveEnrollment(proof, { "Idempotency-Key": "prove" });
    expect(fetch).toHaveBeenCalledTimes(2);
    for (const [index, path, key, body] of [
      [0, "roles", "revoke", revoke],
      [1, "enrollments/prove", "prove", proof],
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
