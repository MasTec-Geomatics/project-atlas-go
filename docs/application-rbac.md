# Application permissions

## Administer access

After [initial setup](identity-foundation.md), sign in as a full administrator and open `/admin/access`. The [API contract](../contracts/openapi.json) defines GET and POST at `/api/v1/admin/access`. Both require `manage_roles` and the full set of administrative permissions. The API checks access on the server, including when a caller bypasses the page.

- **Users.** Verify the intended account in the configured tenant. Enter its exact subject, name and email. The API takes the issuer from the administrator's verified session. New users start active with no roles. Only an inactive user with an active identity link can be reactivated. Do not substitute an email address for a subject.
- **Roles.** Create or edit a named role by selecting registered permissions. Review all current assignees before expanding a role. A change affects everyone holding it. You can grant only permissions you hold, and you cannot add permissions to a role you hold.
- **Assignments.** Grant or revoke a role for an active user. You cannot assign a role to yourself. Review overlapping roles because another assignment may still grant the same permission. The API uses decimal strings for integer IDs and versions. Status changes use the current user version. Role edits and assignments use the current role version. A revoke also identifies the exact assignment, so a stale request cannot remove a replacement grant. Refresh before resubmitting a conflicting change.
- **Deactivation.** Deactivate another Atlas user to remove assignments and block protected access. You cannot deactivate yourself. Reactivation requires fresh authentication and new grants. Handle provider sessions and direct PostgreSQL access separately. A database administrator must review login rights, inherited memberships and live sessions when removing database access.

## Permission checks

Go verifies the provider session and resolves the active link, user, session cutoff and permission against current Atlas data. The `atlas_auth.effective_permissions` view joins `users`, `user_roles`, `roles` and `role_permissions`. Access is the union of explicit permissions on active roles. Role labels and provider claims confer no authority. Newly registered permissions start unassigned.

| Seed role | Initial grants |
| --- | --- |
| Standard user | `use_application`, `view_profile` |
| Maintainer | Both general permissions and the eleven reference permissions below |
| Admin | All Maintainer permissions and the full administrative set |

The administrative set retains `manage_registry`, `manage_employees`, `manage_identities`, `manage_roles`, `manage_assignments`, `manage_database` and `review_audit` for compatibility. Historical permission names do not enable retired endpoints or confer PostgreSQL privileges. PostgreSQL protects the last active, linked full administrator after activation.

| Permission | Reference operation |
| --- | --- |
| `view_reference` | Read layers, sources, loads and source check results |
| `submit_loads` | Submit a load batch |
| `cancel_loads` | Cancel a run |
| `check_sources` | Submit and stream source checks |
| `inspect_sources` | Inspect a source draft and stream diagnostics |
| `edit_sources` | Create or revise a source |
| `import_sources` | Preview or apply an import |
| `retry_loads`, `rollback_sources`, `schedule_loads`, `publish_reference` | Reserved for controls without a current HTTP operation |

Health and static state codes remain public. Missing or invalid credentials and sessions invalidated by a cutoff return 401. Unlinked subjects, inactive users with otherwise valid sessions and missing grants receive 403. Unavailable verification or policy lookup returns 503.

Reference writes require a current permission check before submission. Diagnostic streams check the bearer token’s expiry, identity link, user status, session cutoff and permission before each event. When the token expires or access is revoked, the stream withholds the event and closes. Atlas requests cancellation of an interrupted draft inspection. Submit it again with a valid token and permission. Submitted source-check batches continue independently. Committed ETL jobs continue under service authority with the original actor.

Database triggers record changes to the access tables. Successful administration requests also record the acting user. Permission checks record admission denials. Directory reads and rolled-back edits do not create change records.

## Database access

Use the [local grants](../deploy/local/README.md) as the runtime privilege reference. The ordinary `atlas_api` login reads authorization data and records denials through a restricted function. It cannot administer users, change roles or insert successful audit events. A separate `atlas_admin` pool uses `ATLAS_ADMIN_PASSWORD` for application administration. Keep both logins separate from the migration owner, host bootstrap credentials and ETL worker.

Database administrators use ordinary PostgreSQL roles and grants for [direct QGIS access](adr/0019-read-only-reference-database-access.md). Assign only the required group to each individual login and verify access to existing and future objects, including shared styles. Check [grant rehearsal evidence](grants-rehearsal.md) when migrating inherited layers.
