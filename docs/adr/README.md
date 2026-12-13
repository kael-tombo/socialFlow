# Architecture decisions

Ecosystem decisions live in one place: Banyan's
[ADRS.md](https://github.com/kael-tombo/banyan/blob/docs/ecosystem-architecture/docs/ecosystem/ADRS.md). This page says
which of them bind SocialFlow and adds only what is specific to it. Numbers are Banyan's unless they start with SF.

| Topic | Decision | Status |
| --- | --- | --- |
| Which SocialFlow | ADR-04: Lite is the publisher; the fork is parked | **Accepted** 2026-12-11 |
| REST, MCP and gRPC | ADR-06: REST between products, MCP for agents, no gRPC | **Accepted** 2026-12-11 |
| Events | ADR-07: signed webhooks from an outbox, no broker | **Accepted** 2026-12-11 |
| Go-first; Python | ADR-01, ADR-10: new credential, ingestion and scheduler services in Go; no rewrites; no Python to retire | Proposed |
| Service shape | ADR-02: modular monolith per product | Proposed |
| CB agent platform; agent runtimes | ADR-03, ADR-05: CB runs agents and never publishes; no agent runtime in SocialFlow | Proposed |
| Database ownership | ADR-08: one database per product | Proposed |
| Provider abstraction | ADR-09: shared descriptor, separate registries | Proposed |
| Media | ADR-11: SocialFlow owns media when it is needed | Proposed |
| Social intelligence | ADR-12: in Banyan. **The new brief says SocialFlow** | Proposed; needs a decision |
| Identity, secrets, cost, deployment | ADR-13, ADR-14, ADR-15 | Proposed |

## SF-ADR-1: When the result of a publish is unclear, stop

**Status:** in force since `08fd336`; extended 2026-12-13.
**Context.** LinkedIn and X accept no idempotency key, so a retry after an unclear answer can post twice.
**Decision.** Such a post ends `failed` and is never sent again under the same key. The check and the claim are one SQL
statement, and publishing uses only the row that statement returns.
**Consequences.** Some posts that did not go out wait for a person. That is preferred to a duplicate in someone's name.
**Open.** Whether 500, 502 and 503 should count as unclear (SF-03).

## SF-ADR-2: One process per SQLite file

**Status:** in force; written down 2026-12-13.
**Context.** Startup closes every `queued` post as interrupted, which is only right if no other process is publishing.
**Decision.** Run one instance, and stop the old one before starting the new one.
**Would change it.** A need for zero-downtime deploys or a second worker. Then use leases with expiry, and PostgreSQL.
