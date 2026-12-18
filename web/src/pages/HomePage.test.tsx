import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";

import { renderRoute } from "@/test/render";

describe("HomePage", () => {
  afterEach(() => vi.unstubAllEnvs());

  it.each(["1.2.3", "v1.2.3"])("shows one version prefix for %s", async (version) => {
    vi.stubEnv("VITE_APP_VERSION", version);
    renderRoute("/");
    expect(await screen.findByText("v1.2.3")).toBeInTheDocument();
  });

  it("shows the Atlas heading", async () => {
    renderRoute("/");

    expect(await screen.findByRole("heading", { name: "Project Atlas" })).toBeInTheDocument();
  });

  it("shows dev as the version when the build has no version", async () => {
    renderRoute("/");

    expect(await screen.findByText("dev")).toBeInTheDocument();
  });

  it("links to access administration", async () => {
    renderRoute("/");
    expect(await screen.findByRole("link", { name: "Users and roles" })).toHaveAttribute(
      "href",
      "/admin/access",
    );
  });

  it("links to the Reference Loaders page", async () => {
    renderRoute("/");

    const link = await screen.findByRole("link", { name: "Reference Loaders" });
    expect(link).toHaveAttribute("href", "/admin/reference");
  });
});
