# Current state

Audited 2026-12-13 on `feat/linkedin-refresh-and-webhooks` at `6765f86`. This covers SocialFlow Lite in depth and its
neighbours only where they touch it. Banyan's
[ecosystem review](https://github.com/kael-tombo/banyan/blob/docs/ecosystem-architecture/docs/ecosystem/ECOSYSTEM_ARCHITECTURE_REVIEW.md)
(2026-12-11) covers the rest and is not repeated here.

## What exists

| Component | What it is | Maturity | Evidence |
| --- | --- | --- | --- |
| SocialFlow Lite (this branch) | Go 1.26, standard-library HTTP, one SQLite file. LinkedIn personal profiles and X, text only | IMPLEMENTED_UNVERIFIED | Tests pass; Banyan's real adapter passes against it over REST and MCP with stand-in platforms. **No real post has ever been published** |
| SocialFlow (`main` of this repository) | Rebrand of OpenPost, also Go: 1,099 Go files, about 20 platform adapters, web and mobile apps | EXPERIMENTAL, parked by ADR-04 | Not run in this audit. One local checkout has all 6,903 files staged for deletion; `main` on GitHub is intact |
| SocialFlow.ai (2025 prototype) | React front end, Java modules | DEPRECATED | Its own README says social login, publishing and analytics are not connected and the Java back end does not run |
| Banyan | TypeScript. The only consumer of this API | IMPLEMENTED_UNVERIFIED against live platforms | CI green 2026-12-10; webhook receiver added 2026-12-13 |
| CB agent platform | TypeScript. Runs agents for products | Operational for internal use only | CI green 2026-12-13. Its SocialFlow adapter is, in its own words, "a pattern, not a fit-tested integration" |

## Go and Python

There is no Python to migrate. This branch is entirely Go. The parked fork has two `.py` files, both for a marketing
video. Banyan and the CB platform are TypeScript, and nothing measured here argues for moving them. The brief's
Python-to-Go stages therefore have no work in them.

## Baseline

| Check | Result |
| --- | --- |
| `gofmt`, `go vet` | Clean |
| `go test ./...` | Pass. Coverage: server 75%, doctor 85%, oauth1 88%, store 25%, providers 15% (both also exercised through the server tests), cmd 0% |
| `go test -race` | Not run locally (needs cgo). CI last ran it on `socialflow-lite` on 2026-11-07. **It has never run on this branch** |
| Container, idle | 5.3 MiB of memory; healthy 0.3 s after start; image 6.3 MB compressed; clean exit on stop |
| Vulnerability scan | Not run |
| Load test | Not run; no throughput claim is made |
| Live LinkedIn and X | Not run; needs developer apps |

## Findings

| ID | Severity | Finding | Status |
| --- | --- | --- | --- |
| F1 | High | **Double post on overlapping retries.** Publishing used the caller's copy of a post, read before the claim. If another retry had moved on meanwhile, a thread part already live was posted again, and a post marked "may have gone out" was sent again | Fixed; two tests failed before, pass now |
| F2 | High | **The Docker image could not start on a new volume.** `/data` belonged to root and the process does not run as root, so the documented `docker run` command failed. Both of Banyan's compose files mount a volume the same way | Fixed; reproduced on the old image, verified on the new one; CI now checks it |
| F3 | Medium | **Double post after a failed save.** A thread part that went live but whose id could not be stored was reported as safe to retry | Fixed, with a test |
| F4 | High before agents get keys | **API keys had no scopes.** Every key could publish and disconnect accounts. The limits on the OpenCode operator lived only in OpenCode's configuration | Fixed 2026-12-14 (SF-02): keys carry `read`, `publish` or `manage` |
| F5 | Medium | **500, 502 and 503 on a create are retried as if nothing was posted.** Only 504 is treated as unknown. A platform that posts and then answers 5xx would get a duplicate | Open: SF-03 |
| F6 | Medium | **Only one process may run per database.** At startup every post marked `queued` is closed as interrupted, including one another instance is publishing at that moment, for example during an overlapping deploy | Documented in the README; SF-05 |
| F7 | Medium | **X length counts every character as one.** X counts many, including emoji and Chinese, Japanese and Korean text, as two. Such a post passes here and is refused by X, possibly halfway through a thread | Fixed (SF-04): counted as X's published `twitter-text` 3.1.0 does. Not tested live |
| F8 | Medium | **The connect link does not say which organisation it is for.** Whoever opens it attaches their own account to that organisation | Open: SF-06 |
| F9 | Medium | **No alerts or metrics.** Failed posts and dead webhook events are visible only in logs and the database | Open: SF-07 |
| F10 | Low | A post whose final status could not be saved stays `queued` until the next restart | Open: SF-05 |
| F11 | Low | Expired connect sessions are never deleted | Open: SF-05 |
| F13 | High | **`doctor` rejected every LinkedIn app, valid or not.** LinkedIn refuses the test code with 401 before it looks at the client, even for a client id that does not exist | Fixed 2026-12-14; checked live with valid and wrong credentials |
| F12 | Low | One webhook endpoint serves every organisation, so a second consumer would see the first one's events | Open; no second consumer exists |

No duplicated adapters, OAuth flows, credential stores or provider registries exist inside this branch. Across the
ecosystem, the parked fork duplicates LinkedIn and X; ADR-04 already settles that.
