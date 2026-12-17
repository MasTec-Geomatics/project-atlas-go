import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vite-plus/test";

import { renderRoute } from "@/test/render";

vi.mock("@clerk/react", () => ({
  ClerkProvider: ({ children }: { children: ReactNode }) => children,
  SignInButton: () => null,
  UserButton: () => null,
  useAuth: () => ({
    isLoaded: true,
    isSignedIn: true,
    sessionId: "fixture",
    getToken: async () => "token",
  }),
}));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
});

const id = "9007199254740993";
const role = {
  id: "2",
  name: "Reader",
  version: "9007199254740995",
  permissions: ["view_reference"],
};
const assignment = { role_id: "2", assignment_id: "3ba977cd-ace0-452d-b36c-d00ce2713c41" };
const person = {
  id,
  name: "Alex",
  email: "alex@example.org",
  version: "4",
  status: "active",
  assignments: [assignment],
};

function openAdmin(status = 204, user = person) {
  vi.stubEnv("VITE_CLERK_PUBLISHABLE_KEY", "fixture");
  const commands: unknown[] = [];
  const fetch = vi.fn(async (_url: string, init: RequestInit) => {
    if (init.method === "POST") {
      if (typeof init.body !== "string") throw new Error("Expected a JSON command");
      commands.push(JSON.parse(init.body));
      return new Response(null, { status });
    }
    return Response.json({
      users: [user],
      roles: [role, { id: "3", name: "Editor", version: "7", permissions: ["edit_sources"] }],
      permissions: ["view_reference", "edit_sources"],
    });
  });
  vi.stubGlobal("fetch", fetch);
  renderRoute("/admin/access");
  return { user: userEvent.setup(), commands, fetch };
}

it("loads users with the active session and revokes only the reviewed assignment", async () => {
  const { user, commands, fetch } = openAdmin();
  await user.selectOptions(await screen.findByLabelText("User"), id);
  expect(fetch.mock.calls[0][0]).toBe(new URL("/api/v1/admin/access", document.baseURI).href);
  expect(new Headers(fetch.mock.calls[0][1].headers).get("Authorization")).toBe("Bearer token");
  await user.click(screen.getByRole("button", { name: "Revoke Reader" }));
  await waitFor(() =>
    expect(commands).toEqual([
      {
        action: "revoke",
        user_id: id,
        role_id: "2",
        assignment_id: assignment.assignment_id,
        version: role.version,
      },
    ]),
  );
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
});

it("reports stale data and does not retry an assignment after a conflict", async () => {
  const { user, commands } = openAdmin(409);
  await user.selectOptions(await screen.findByLabelText("User"), id);
  await user.selectOptions(screen.getByLabelText("Role to assign"), "3");
  await user.click(screen.getByRole("button", { name: "Assign role" }));
  expect(await screen.findByText(/review the latest/i)).toBeVisible();
  expect(commands).toEqual([{ action: "assign", user_id: id, role_id: "3", version: "7" }]);
});

it("clears user data when administrative access is denied", async () => {
  const { user } = openAdmin(403);
  await user.selectOptions(await screen.findByLabelText("User"), id);
  await user.click(screen.getByRole("button", { name: "Revoke Reader" }));
  expect(await screen.findByText("Access denied")).toBeVisible();
  expect(screen.queryByLabelText("User")).not.toBeInTheDocument();
});

it("saves only checked permissions with the reviewed role version", async () => {
  const { user, commands } = openAdmin();
  await user.selectOptions(await screen.findByLabelText("Role"), "2");
  await user.click(screen.getByRole("checkbox", { name: "edit_sources" }));
  await user.click(screen.getByRole("button", { name: "Save role" }));
  await waitFor(() =>
    expect(commands).toEqual([
      {
        action: "edit_role",
        role_id: "2",
        version: role.version,
        name: role.name,
        permissions: ["view_reference", "edit_sources"],
      },
    ]),
  );
});

it("creates a user with an explicit provider subject and no implicit roles", async () => {
  const { user, commands } = openAdmin();
  await user.click(await screen.findByRole("button", { name: "Add user" }));
  await user.type(screen.getByLabelText("Name"), "Sam");
  await user.type(screen.getByLabelText("Email"), "sam@example.org");
  await user.type(screen.getByLabelText("Provider user ID"), "user_012");
  await user.click(screen.getByRole("button", { name: "Create user" }));
  await waitFor(() =>
    expect(commands).toEqual([
      { action: "create_user", name: "Sam", email: "sam@example.org", subject: "user_012" },
    ]),
  );
});

it("cancels deactivation without a request and submits the reviewed user version on confirmation", async () => {
  const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
  const { user, commands } = openAdmin();
  await user.selectOptions(await screen.findByLabelText("User"), id);
  const button = screen.getByRole("button", { name: "Deactivate" });
  await user.click(button);
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining("Alex"));
  expect(commands).toEqual([]);
  await user.click(button);
  await waitFor(() =>
    expect(commands).toEqual([{ action: "deactivate", user_id: id, version: person.version }]),
  );
});

it("reactivates an inactive user without assigning any roles", async () => {
  const { user, commands } = openAdmin(204, { ...person, status: "inactive", assignments: [] });
  await user.selectOptions(await screen.findByLabelText("User"), id);
  expect(screen.queryByLabelText("Role to assign")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Activate" }));
  await waitFor(() =>
    expect(commands).toEqual([{ action: "activate", user_id: id, version: person.version }]),
  );
});

it("requires a name and sends only permissions chosen for a new role", async () => {
  const { user, commands } = openAdmin();
  const create = await screen.findByRole("button", { name: "Create role" });
  await user.click(create);
  expect(await screen.findByText("Enter a role name.")).toBeVisible();
  expect(commands).toEqual([]);
  await user.type(screen.getByLabelText("Role name"), "Observer");
  await user.click(screen.getByRole("checkbox", { name: "view_reference" }));
  await user.click(create);
  await waitFor(() =>
    expect(commands).toEqual([
      { action: "create_role", name: "Observer", permissions: ["view_reference"] },
    ]),
  );
});

it("keeps legacy pending users blocked until their identity is verified", async () => {
  const { user } = openAdmin(204, { ...person, status: "pending", assignments: [] });
  await user.selectOptions(await screen.findByLabelText("User"), id);
  expect(screen.queryByRole("button", { name: "Activate" })).not.toBeInTheDocument();
  expect(screen.queryByLabelText("Role to assign")).not.toBeInTheDocument();
  expect(screen.getByText(/verify and link/i)).toBeVisible();
});
