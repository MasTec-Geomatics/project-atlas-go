# Atlas reference research

Offline only. Python 3 standard library and SQLite with JSON support. From this directory run
`python3 scripts/catalog.py check` and `python3 -m unittest discover -s tests`.
Reconstruct into a fresh path with `python3 scripts/catalog.py rebuild --output /tmp/new-atlas.sqlite3`.
Never connect to operational databases. No application or deployment dependencies.

Adapted from [SurveyOS Reference 3a53458](https://github.com/TechSolvd/surveyos-reference/tree/3a53458f857ee934c516a137028b092b350f219c)
including the first migration's dataset, method and evidence relations, the second's permissions and endpoint checks,
the third's state roster, and the Python export and reconstruction procedure. Atlas replaces state-specific
title filters and baseline counts with explicit routes, seed references and comparisons.

## Maintenance

One curator imports reviewed findings with foreign keys enabled in one transaction.
Apply new numbered migrations to a working copy. Use stable integer keys, check existing products and methods
before inserting, and append verification and rights observations even for contradictions.
Select the newest observation date, preferring non-historical observations on the same date and breaking ties by ID for inventory, consult verification-history and rights for chronology.
Use evidence IDs for citations and repeat dates on observations when revisiting a URL. Select the current policy by check date and then by link ID. Run validate before commit,
replace the catalog, run the export command, check, tests and review the SQL diff. Never accept credentials,
private hostnames, restricted features or payloads. Record blank for unknown facts. A blank endpoint requires discovery.
Add each new state under US, cite its official roster in state_rounds, and add localities and the complete topic matrix.
Keep federal methods shared. Local partial requires a linked lead. Open means insufficient local evidence, even with a national substitute.

Historical includes configuration and inherited findings (see origin). Documented requires publisher text, metadata a service description,
sample a permitted bounded retrieval, full a verified complete acquisition. Failed and unresolved retain uncertainty.
Choose P0 for control, location and immediate constraints, P1 for repeated planning, P2 for context and P3 for specialist use.
Recheck critical routes and rights before every pilot and within 90 days, other context within 180 days. Verify operational restrictions at use.
Compare identifiers, vintage, counts, CRS, accuracy and rights before promoting a method. Access labels describe a channel.
Unknown rights block the affected use. Record price, extent, renewal and currency separately. Never aggregate overlapping quotes.

## Qualification decisions

Each entry in `state_rounds` covers the state and its descendants in `jurisdictions`. States outside these rounds do not require decisions. For each state under review, select a method for each distinct dataset and assign one primary disposition. Preserve other endpoints and findings. Record a federal or alternative reference only when it points to a different dataset in the applicable geography. A statewide or federal lead supplies context for a local gap without changing local evidence. The most recent verification of a proposed route must be a successful bounded check with a current policy. Retain qualifications as disabled planning proposals pending operational acceptance. For buffered state sources set the optional clip flag in proposal_options. Federal clipping follows the registry.

Provider registration is an environment prerequisite, independent of research eligibility. See the [decision vocabulary](reports/ms-dispositions.md). The selected endpoint and cited rights support the stated research use only. Attribute the distribution, limit fields to those needed, confirm traffic permission and preserve applicable notices before any transfer. New releases require new evidence.
