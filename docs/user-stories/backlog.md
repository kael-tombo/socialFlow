# Backlog

2026-12-13, in order. A story is done when its tests have run, its docs are updated and the result is in
[worklog.md](../../worklog.md). Every story keeps the Banyan contract passing
(`scripts/socialflow-integration-check.ts` in Banyan).

| ID | Story | Accepted when | Status |
| --- | --- | --- | --- |
| SF-00 | As a founder, my post goes out once even when retries overlap, and the container starts on a new server | F1, F2 and F3 have tests that failed before the fix | Implemented; merged 2026-12-14 |
| SF-01 | As a founder, I see one real LinkedIn post and one real X thread published by SocialFlow | Banyan's `smoke:socialflow -- --publish` passes on real accounts | **LinkedIn post done** 2026-12-14, from a local instance and not through Banyan. X and the Banyan smoke test are blocked: they need an X developer app and a public HTTPS host |
| SF-02 | As an operator, I give an agent a key that can only read | Keys carry `read`, `publish` or `manage`. A read key gets 403 on every change, over REST and MCP. Existing keys keep working | Implemented 2026-12-14; needs merge |
| SF-03 | As a founder, a platform error after a post was accepted does not post it again | A decision on 500, 502 and 503 is recorded and tested | Needs a decision; best taken with evidence from SF-01 |
| SF-04 | As a founder writing in Japanese or with emoji, I learn that a thread is too long before any of it is posted | X's published length examples pass | Implemented; needs `go test ./...` in CI and merge. Compared with answers from X's `twitter-text` package, not with its separate conformance files |
| SF-05 | As an operator, an interrupted post is settled without a restart, and old connect sessions are removed | Both run in the hourly pass; a post still being published is never touched | Ready |
| SF-06 | As a person connecting an account, I see which organisation I am connecting it to | A page names the organisation and asks before the platform's sign-in opens | Ready |
| SF-07 | As an operator, I hear about failed posts and dead webhooks without reading logs | Counts are exposed behind a key; one alert path is documented | Ready |
| SF-08 | As a developer, I can read the API as OpenAPI | The file is checked against real responses in tests | Ready; low |
| SF-09 | As Banyan, I get platform metrics for a published post | Requires platform access that allows it | Blocked by SF-01 |
| SF-10 | As a CB agent, I can read account capabilities | One real call through CB's tool gateway | Ready once SF-02 is merged |
| SF-11 | As a strategist, I can search public social content | See [monid.md](../integrations/monid.md) | Blocked: source of the data, and who owns it |

**Rollback.** SF-00 changes no schema and no API, so the previous build runs on the same database. SF-02 and SF-05 may
only add columns.

**Not planned, because nothing needs it yet:** a provider registry, a message broker, PostgreSQL, media storage, a second
deployable service, SDKs, further platforms.
