# Contributing to Project Atlas

Use the [README](README.md) for product context, [architecture](docs/architecture.md) for component boundaries, and the [ADR index](docs/adr/README.md) for decisions. The independent Python repository provides behavioral reference material, including its implementation and tests.

## Workspace and prerequisites

| Path | Work | Environment |
| --- | --- | --- |
| `api/` | Go API and worker executables in one Go module | GoLand |
| `web/` | React and TypeScript frontend | WebStorm |
| `deploy/` | Deployment and infrastructure configuration | Repository root workspace |
| `docs/` | Architecture, decision records and database designs | Repository root workspace |
| `contracts/` when introduced | Shared OpenAPI and integration contracts | Repository root workspace |
| Future Python component | Approved specialized processing | PyCharm |
| Repository root | Git, documentation and cross-component operations | Terminal, tmux and NeoVim |

The planned development toolchain includes Git, GitHub CLI, Go, Node.js, Bun, Just, Docker with Compose and the Doppler CLI. Spatial feature work also needs GDAL/OGR and disposable PostgreSQL/PostGIS infrastructure. Component manifests and CI will establish versions when tooling lands. The root Justfile currently contains no recipes. Feature setup, generation and startup instructions belong alongside their implementation.

Use Go Modules in `api/` and Bun in `web/`. Use uv or Cargo when an approved component needs Python or Rust. Commit applicable manifests and lockfiles. Document the purpose and compatibility of routine dependencies within the accepted architecture. Obtain owner approval for architectural replacements or material licensing or security risks. See the [accepted stack](docs/adr/README.md). Keep component tooling independent and use Just for cross-component commands.

## Branches and pull requests

Use trunk-based development. `main` is the stable integration branch. Merge through protected pull requests and delete short-lived branches after merging. Environments do not have branches. A merge runs CI and never deploys to production. [Release tags](docs/releases.md) require separate, explicit owner authorization.

1. Branch from current `main`. Use `feat/*` for features, `fix/*` for bugs, `chore/*` for maintenance and infrastructure, or `hotfix/*` for urgent production corrections. Use lowercase kebab-case, for example `hotfix/production-startup`. Hotfixes follow the same review and release gates.
2. Keep changes scoped to the feature or issue. Use Conventional Commits, such as `feat(tasks): support atomic claims`.
3. Open a pull request using the [template](.github/pull_request_template.md). Link the issue when one exists, explain the rationale, and include actual test results, known limitations and rollout considerations.
4. Resolve review feedback and applicable checks before merging through the protected-branch workflow. Keep secrets, personal IDE settings and unrelated changes out of the pull request.

Agents require explicit authorization before committing, pushing or opening pull requests. Sign every commit, including merges, and credit each contributing AI with a `Co-authored-by` trailer. See [AGENTS.md](AGENTS.md).

## Feature-based test-driven development

Define expected behavior, including existing behavior that callers rely on. Write the feature's tests together and implement against them. Cover success, failure and meaningful edge cases. Include concurrency and transaction tests for atomic claims, access enforcement, ingestion publication and recovery where applicable.

Use Go's standard testing package and Testcontainers for real PostgreSQL/PostGIS integration tests. Use Vitest and Testing Library for frontend behavior. Keep fixtures and test databases isolated from operational environments. Review original tests and implementation before translating behavior.

Scope Go formatting and analysis to `api/` using gofumpt and goimports through golangci-lint. Scope TypeScript, frontend formatting, lint and CSS checks to `web/`, using its configured tools. IDEs and CI should use the same component-level settings.

## Contracts, migrations and documentation

Update the OpenAPI contract when API behavior changes, regenerate both affected targets using configured tools and review generated differences. Preserve operation IDs and client compatibility. Record approval for breaking changes and plan overlapping API versions.

Keep separate `atlas` and `reference` migration histories. Append version-controlled SQL migrations. Preserve applied revisions, ownership boundaries and database security. Test constraints, grants and auditing with real PostgreSQL/PostGIS. Use additive changes before a blue/green switch and defer incompatible cleanup until old consumers retire. Review the [database evidence](docs/architecture.md#database-design-evidence) before baselining either database.

Update user-facing or operational documentation alongside the change. Record significant architectural decisions through the [ADR process](docs/adr/README.md). Document actual implementation status, public interfaces and non-obvious rules.

## Definition of done

- Requested behavior is implemented and exercised by relevant tests.
- Applicable tests, formatting and lint checks pass, with executed checks reported.
- Contracts and generated clients are current, and required migrations are included and tested.
- Authorization, integrity, compatibility and deployment effects are reviewed.
- Documentation matches implementation, unrelated changes are excluded, and limitations and unverified behavior are disclosed.
