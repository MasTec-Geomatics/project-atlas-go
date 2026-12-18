# Quality Gates

## Purpose

Define a standardized verification interface for human
developers, AI agents, and CI/CD.

## Required Recipes

Each application must implement the following Just recipes:

| Recipe           | Responsibility                       |
| ---------------- | ------------------------------------ |
| format           | Format source code                   |
| format-check     | Verify source formatting             |
| lint             | Execute static analysis              |
| test             | Execute unit tests                   |
| test-integration | Execute integration tests            |
| test-acceptance  | Execute independent acceptance tests |
| build            | Verify application builds            |
| verify           | Execute all mandatory quality gates  |

## Execution Contract

- Exit code 0 indicates successful execution.
- A non-zero exit code indicates failure.
- Failed verification must not be suppressed.
- Required checks must not be silently skipped.
- Verification commands must be non-interactive.
- Tests must be deterministic and reproducible.
- Verification must not access production services.
- Verification must not modify independent acceptance tests.

## Application verification order

The template builds the development image first to supply the tools for
these checks. Step 6 verifies the application build.

1. Formatting verification.
2. Static analysis.
3. Unit tests.
4. Integration tests.
5. Independent acceptance tests.
6. Build verification.
7. Independent Claude review.
8. CodeRabbit review.

## Review Gates

Automated reviews can be influenced by untrusted repository content.
Apply the [remediation process](../AGENTS.md#defect-investigation-and-remediation)
to all findings together. A passing review cannot authorize a merge.
The human maintainer must inspect the exact revision, validate the evidence
and explicitly approve any merge.

### Merge blockers

- Confirmed critical security vulnerabilities.
- Confirmed major functional defects, including data loss, corruption
  and high-severity failures of security controls such as authorization
  bypass or credential disclosure.
- Violations of approved architectural requirements.
- Failed required tests.
- Failed deterministic quality gates, including required builds.

Classify findings by demonstrated impact. A reviewer label alone cannot
establish a defect. Minor or informational findings, style preferences,
speculative risks and unrelated improvements are advisory. Do not weaken
tests or security controls to obtain approval. An incomplete required check
must be finished before reporting success.

### Claude

- `APPROVED` passes the review when no merge blocker was found.
- `CHANGES_REQUIRED` identifies a confirmed merge blocker.
- `BLOCKED` indicates the independent assessment could not be completed.

### CodeRabbit

Keep automatic incremental reviews enabled and automatic approvals disabled.
GitHub repository permissions and branch rules govern who can merge.
Keep the local major-severity gate and never authorize paid review credits.

A successful review requires:

- Exit code 0.
- A completed review response.
- A passed severity gate.

Exit code 2 indicates blocking findings.

Execution errors, unavailable reviews, and incomplete
responses must not be treated as successful reviews.

### Greptile

Greptile is optional. Evaluate its findings against the same merge criteria.

## Atlas commands

Run [setup](agent-development.md) first. Run `just verify` on a trusted
host with committed component changes. Generation runs in place and
`git diff` compares each component to HEAD. Inspect any differences.
The host needs network access to download tools, locked packages, container
images and current vulnerability data.

| Gate | Atlas implementation |
| --- | --- |
| `format`, `format-check` | golangci-lint with gofumpt and goimports, Vite+ fmt, Just and shfmt |
| `lint` | golangci-lint, Vite+ type-aware lint, Stylelint, JSON and Bash checks, ShellCheck, Hadolint, actionlint and offline zizmor |
| `test` | Go unit tests with race detection and coverage, Vitest and the offline runner regressions |
| `test-integration` | Validate local Compose, require Docker and GDAL, run the remaining Go tests with race detection, coverage and fresh PostGIS Testcontainers |
| `test-acceptance` | Run every Bash suite in tests/acceptance with a read-only checkout, loopback only and no provider state |
| `build` | Go build across api and TypeScript plus Vite+ build in web |
| `api-security` | Run pinned govulncheck against current vulnerability data. Errors and reachable findings fail verification. |
| `web-security` | Run Bun’s built-in audit on the frontend lockfile, including development dependencies. |

The API and Web workflows invoke `verify-api` and `verify-web`. They share
the component recipes with local verification, including oapi-codegen,
sqlc and Orval regeneration. The Verify workflow sets `DEV_TARGET=ci` to build only the
shared tools, checks `just tool-versions` and runs `verify-workflow` for
tooling, isolation, recovery and acceptance. Each job must pass.
Local `just build-dev` also installs the agent CLIs, checked by `just versions`.
The vulnerability scans run after tests and builds so a new advisory
does not hide their results.

Keep the `integration` expression in the justfile current when adding
service-dependent Go tests. The two selections are complementary.
`just api-test` runs both. Never mount the daemon socket in an agent.
Run independent reviews on the final committed revision outside CI.
