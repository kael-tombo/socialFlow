# Worklog

Append only. Newest last. "Verified" means it was run and the result seen.

## 2026-12-13: Phase Zero audit and SF-00

**Objective.** Establish what exists before changing the architecture.
**Read.** All Go code on this branch. Banyan: SocialFlow client, contract, webhook receiver, ecosystem review and ADRs. CB
agent platform: integration rules and SocialFlow adapter. The parked fork: file tree, dependencies, README. Monid's public
pages. Only this repository was modified.

**Found.**
- The brief assumes Python to replace. There is none; this service is already Go.
- The main boundary decisions were accepted on 2026-12-11 (ADR-04, 06, 07), so they were continued, not redone.
- Three defects that could double-post or stop a deployment: F1, F2 and F3 in
  [current-state.md](docs/architecture/current-state.md).

**Changed.**
- `Store.Claim` returns the claimed row and refuses a post whose outcome is unknown; `execute` uses that row.
- `PostThread` reports an unsaved live part as an unknown outcome.
- The Dockerfile creates `/data` for the non-root user. CI starts the image on a new volume.
- README: code size, and how to operate one instance.

**Ran, with results.**
- Three new tests failed before the fixes and pass after. Full suite passes; the concurrency, scheduling and thread tests
  pass 15 times in a row.
- Old image on a new volume: exit 1, "unable to open database file". New image: key created, REST and MCP answer, clean stop.
- Banyan's `socialflow-integration-check.ts` against this working tree: all checks passed over REST and MCP. The stand-in
  platforms received no duplicates, and the webhooks passed Banyan's signature check.

**Went wrong.** The first image build stalled for over ten minutes on module downloads, finished late and overwrote the tag
of the fixed image, so the fix first looked broken. Rebuilt under its own tag and confirmed.

**Not done.** Race detector (needs cgo; CI runs it), vulnerability scan, load test, any live platform call, running the fork.

**Blocked.** Live publishing: developer apps and a public host. Monid: where its data comes from.

**Next.** Merge this branch into `socialflow-lite`, which Banyan's compose files and CI build from. Then SF-02.

## 2026-12-14: LinkedIn developer apps

**Changed.** The founder supplied two LinkedIn apps. Each is stored only in the gitignored `.env` of the project that uses
it: "SocialFlow" here, for connecting and publishing; "Banyan" in Banyan, for signing in. A new `ENCRYPTION_KEY` was
generated for local use.
**Found and fixed.** `doctor` failed both apps. LinkedIn's token endpoint gives the same 401 for any client when the code is
invalid, so the check could never pass. It now uses token introspection, with tests built from LinkedIn's real answers.
**Verified live.** Both apps' credentials are accepted; wrong ones are refused. No sign-in and no post was made.
**Next.** Register the redirect URLs, confirm the two LinkedIn products, then connect an account. X apps and a public host
are still missing.

## 2026-12-14: first real post, and scoped API keys

**Verified live.** One LinkedIn account connected and one approved post published from a local instance, on the first
attempt. LinkedIn returned the permalink. The redirect URL was registered on the "Banyan" app only, so the local instance
uses that app's credentials for now. X has still never been used live.
**Changed (SF-02).** Keys carry `read`, `publish` or `manage`; each includes the ones before it. The check sits in the
authentication step every REST route and MCP tool call passes through. Refusals are `403` with the existing `auth_failed`
code, because Banyan's contract accepts a fixed list. Existing keys keep every right.
**Tests.** Every route and every MCP tool, for every scope. With the check disabled, they fail.
**Rollback.** The earlier build runs on the same database but ignores scopes, so revoke limited keys first.
**Next.** SF-10 (a read key for the CB agent) or SF-04 to SF-06.

## 2026-12-26: X post length (SF-04)

**Changed.** `internal/xtext` counts a post the way X's published `twitter-text` 3.1.0 does: a link is 23, an emoji or a
Chinese, Japanese or Korean character is 2, and text is normalized first. A thread with a part that is too long is refused
when it is created, and again just before its first part is sent, because a thread scheduled earlier was accepted under the
old count.
**Checked.** The sandbox had no Go toolchain, so the code ran in a Go interpreter (yaegi). 73 recorded answers from X's
package match, and so did 6,000 random posts.
**Not run.** `go build`, `go vet`, `go test`, the server tests, X itself. CI must pass before merging.
**Limits.** Emoji sequences newer than the list in X's package (twemoji-parser 11.0.2) count as their parts, so such a post can be
refused here although X might take it. To renew the tables, see `scripts/xlength`.
**Next.** SF-05 or SF-06.
