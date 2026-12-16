import { useQuery, useQueryClient } from "@tanstack/react-query";
import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { type ReactNode, useState } from "react";
import { afterEach, expect, it, vi } from "vite-plus/test";

import { referenceListLayers } from "@/api/generated";
import { AdminSession, type SessionProviderProps } from "@/auth/AdminSession";
import { render } from "@/test/render";

const { clerkAuth } = vi.hoisted(() => ({ clerkAuth: vi.fn() }));
vi.mock("@clerk/react", () => ({
  ClerkProvider: ({ children }: { children: ReactNode }) => children,
  SignInButton: ({ children }: { children: ReactNode }) => children,
  UserButton: () => <button>Account menu</button>,
  useAuth: clerkAuth,
}));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

// Test-only provider. The application never reads a provider selection from the browser.
function FixtureProvider({ children }: SessionProviderProps) {
  const [id, setId] = useState<string>();
  if (!id) {
    return children({
      status: "signedOut",
      signIn: <button onClick={() => setId("first")}>Sign in</button>,
    });
  }
  return children({
    status: "signedIn",
    sessionId: id,
    getToken: async () => `fixture-${id}`,
    accountMenu: (
      <>
        <button onClick={() => setId("second")}>Switch account</button>
        <button onClick={() => setId(undefined)}>Sign out</button>
      </>
    ),
  });
}

function ProtectedContent() {
  const client = useQueryClient();
  const { data } = useQuery<string>({
    queryKey: ["layers"],
    queryFn: async () => "",
    enabled: false,
  });
  return (
    <button onClick={() => client.setQueryData(["layers"], "first session")}>
      {data ?? "Empty cache"}
    </button>
  );
}

it("keeps the same admin content and generated client behind a replaceable session provider", async () => {
  const user = userEvent.setup();
  const credentials: (string | null)[] = [];
  vi.stubGlobal("fetch", async (_url: string, options: RequestInit) => {
    credentials.push(new Headers(options.headers).get("authorization"));
    return Response.json([]);
  });
  render(
    <AdminSession provider={FixtureProvider}>
      <ProtectedContent />
    </AdminSession>,
  );

  expect(screen.queryByText("Empty cache")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Sign in" }));
  await user.click(screen.getByText("Empty cache"));
  expect(await screen.findByText("first session")).toBeVisible();
  await referenceListLayers();
  await user.click(screen.getByRole("button", { name: "Switch account" }));
  expect(screen.getByText("Empty cache")).toBeVisible();
  await referenceListLayers();
  await user.click(screen.getByRole("button", { name: "Sign out" }));
  expect(screen.queryByText("Empty cache")).not.toBeInTheDocument();
  await referenceListLayers();
  expect(credentials).toEqual(["Bearer fixture-first", "Bearer fixture-second", null]);
});

it("fails closed when production sign-in is unconfigured", () => {
  vi.stubEnv("VITE_CLERK_PUBLISHABLE_KEY", "");
  render(<AdminSession>Protected</AdminSession>);
  expect(screen.getByText("Sign-in is not configured.")).toBeVisible();
  expect(screen.queryByText("Protected")).not.toBeInTheDocument();
});

it("uses the Clerk session by default and keeps SDK errors inside the adapter", async () => {
  vi.stubEnv("VITE_CLERK_PUBLISHABLE_KEY", "fixture");
  const fetch = vi.fn().mockResolvedValue(Response.json([]));
  vi.stubGlobal("fetch", fetch);
  clerkAuth.mockReturnValue({ isLoaded: false });
  const content = () => (
    <AdminSession>
      <ProtectedContent />
    </AdminSession>
  );
  const { rerender } = render(content());
  expect(screen.getByLabelText("Loading sign-in")).toBeVisible();
  expect(screen.queryByText("Empty cache")).not.toBeInTheDocument();

  clerkAuth.mockReturnValue({ isLoaded: true, isSignedIn: false });
  rerender(content());
  expect(screen.getByRole("button", { name: "Sign in to Project Atlas" })).toBeVisible();
  expect(screen.queryByText("Empty cache")).not.toBeInTheDocument();

  const getToken = vi.fn().mockResolvedValueOnce("session").mockRejectedValue(new Error("private"));
  clerkAuth.mockReturnValue({ isLoaded: true, isSignedIn: true, sessionId: "id", getToken });
  rerender(content());
  expect(screen.getByRole("button", { name: "Account menu" })).toBeVisible();
  expect(screen.getByText("Empty cache")).toBeVisible();
  await referenceListLayers();
  expect(new Headers(fetch.mock.calls[0][1].headers).get("authorization")).toBe("Bearer session");
  await expect(referenceListLayers()).rejects.toMatchObject({
    status: 0,
    cause: { message: "Session token unavailable" },
  });
  expect(fetch).toHaveBeenCalledTimes(1);
});

it.each([401, 403])("drops protected data and aborts session requests on %i", async (status) => {
  const user = userEvent.setup();
  const signals: AbortSignal[] = [];
  vi.stubGlobal("fetch", async (_url: string, options: RequestInit) => {
    if (options.signal) signals.push(options.signal);
    return Response.json({}, { status });
  });
  render(
    <AdminSession provider={FixtureProvider}>
      <ProtectedContent />
    </AdminSession>,
  );
  await user.click(screen.getByText("Sign in"));
  await user.click(screen.getByText("Empty cache"));
  expect(screen.getByText("first session")).toBeVisible();
  await act(async () => {
    await expect(referenceListLayers()).rejects.toMatchObject({ status });
  });
  expect(await screen.findByText("Reference access denied")).toBeVisible();
  expect(screen.queryByText("first session")).not.toBeInTheDocument();
  expect(signals[0]?.aborted).toBe(true);
  await user.click(screen.getByText("Retry access"));
  expect(await screen.findByText("Empty cache")).toBeVisible();
});

it("ignores late denials from a previous session", async () => {
  const user = userEvent.setup();
  let deny!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    deny = resolve;
  });
  const fetch = vi.fn(() => pending);
  vi.stubGlobal("fetch", fetch);
  render(
    <AdminSession provider={FixtureProvider}>
      <ProtectedContent />
    </AdminSession>,
  );
  await user.click(screen.getByText("Sign in"));
  const request = referenceListLayers();
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  await user.click(screen.getByText("Switch account"));
  deny(Response.json({}, { status: 403 }));
  await expect(request).rejects.toMatchObject({ status: 403 });
  expect(screen.getByText("Empty cache")).toBeVisible();
});
