# 0028 — Centralized Identity and Access Management

- **Status** — Superseded by the owner’s 2026-12-17 direction to simplify access management in [PR #42](https://github.com/MasTec-Geomatics/project-atlas-go/pull/42).
- **Original decision** — 2026-12-16 in [PR #37](https://github.com/MasTec-Geomatics/project-atlas-go/pull/37).

The earlier decision combined application authorization, provider account management and delegated database access to coordinate offboarding. Its phased roadmap and acceptance requirements are retired.

[ADR 0016](0016-identity-provider-and-application-authorization.md) governs sign-in and application permissions. [ADR 0026](0026-reference-administration-security-and-configuration-auditing.md) governs reference administration. Database administrators manage direct PostgreSQL logins and grants under [ADR 0019](0019-read-only-reference-database-access.md).
