# 0027 — Local development and agent isolation

- **Status** — Accepted
- **Date** — 2026-12-14 (recorded)
- **Decision date** — 2026-12-14
- **Deciders** — Project owner through the Atlas agent development integration request
- **Supersedes** — Only the mise exclusion and Go formatting guidance in [ADR 0010](0010-native-dependency-management-and-just.md)

## Decision

Each component retains its own dependencies, package manager and lockfiles.

Use mise for developer and CI runtimes and tool versions. Keep dependency
resolution in Go Modules and Bun with Socket Firewall for supported downloads.
Use golangci-lint with gofumpt and goimports in the Go module. Keep the
existing Vite+ and Stylelint configuration in the web project.

The maintainer chose a reusable environment with native agent functionality
and no orchestration application. Separate long-lived agent clones can drift
to different revisions and require manual setup.

Use a single trusted checkout, one image and short-lived role containers.
Run roles sequentially. Share the source revision while keeping provider
state separate. Docker enforces the workspace mounts and supplies the Linux
isolation boundary because nested user namespaces are unavailable on some
hosts. The host controls Docker and runs the final checks.

This permits local Git commits and temporary worktrees. It requires trust
in the checkout, review of host-executable files, and a secret-free working
directory. Use a separate clone for each concurrent task or trust domain.

Keep the [application Compose project](../../deploy/local/README.md) separate.
Testcontainers runs on a trusted host or CI runner. Giving a role container
access to the daemon would undermine all of its mount restrictions.
See the [developer guide](../agent-development.md) for provider state,
trust boundaries and recovery.
