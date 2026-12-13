# Target state

Status: **proposed**, except where a row says accepted. It continues decisions accepted on 2026-12-11 instead of
starting again.

## Who owns what

| Capability | Owner | Status |
| --- | --- | --- |
| Accounts, platform OAuth, tokens, publishing, scheduling, delivery results | SocialFlow | Accepted (ADR-04); built |
| Platform metrics for published posts | SocialFlow | Proposed; not built |
| Media files and platform variants | SocialFlow | Proposed; not built |
| Goals, strategy, drafts, approvals, campaign results, credits | Banyan | Built |
| Public social research (search, trends, creators) | **Undecided** | The brief says SocialFlow; proposed ADR-12 says Banyan, which already has a trend radar |
| Running agents: routing, budgets, audit, tool rules | CB agent platform | Built; internal use only |

Approval stays with the product that shows the text to a person. SocialFlow receives approved text. An agent platform's
permission never replaces a SocialFlow key.

## How they connect

```
 Banyan ── REST, Idempotency-Key ───────────▶ SocialFlow Lite ──▶ LinkedIn, X
   ▲                                             │
   └── signed webhooks, at least once ───────────┘
 A person's own agent ── MCP, same API key ───▶ SocialFlow Lite
 CB agent platform ── read-only tools, later ─▶ SocialFlow Lite   (needs scoped keys first: SF-02)
```

REST between products, MCP for agents and signed webhooks for events are accepted (ADR-06, ADR-07). gRPC, a message
broker, Redis, PostgreSQL and Kubernetes are not proposed: no measured need exists.

## When something is down

| Down | Effect on SocialFlow |
| --- | --- |
| Banyan | Scheduled posts still go out. Webhooks are retried, up to 10 attempts |
| CB agent platform, any model provider, Monid | None. Nothing here calls them |
| LinkedIn or X | Scheduled posts retry up to 5 times, then end `failed`. An unclear result stops for a person |
| SocialFlow itself | Scheduled posts go out late, after restart. A post interrupted mid-publish is never sent again automatically |

## Shape of the code

Keep the modular monolith. A second read or media provider would justify small capability interfaces in
`internal/providers`. Today there are two providers, both publishers, and a `switch` on the platform name is clearer
than a registry. Expand by porting one adapter at a time from the parked fork, when a customer needs that platform.
