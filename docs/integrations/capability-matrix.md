# Integration capability matrix

2026-12-13. "Built" means implemented and tested against stand-in servers. **Nothing here has been verified on a live
platform.**

| Operation | LinkedIn (personal) | X |
| --- | --- | --- |
| Sign-in | OAuth 2.0, `openid profile w_member_social` | OAuth 1.0a user context |
| Publish text | Built, 3,000 characters | Built, 280 per post by X's own count: a link is 23, an emoji or a Chinese, Japanese or Korean character is 2 |
| Threads | No | Built; resumes after a failure |
| Schedule, cancel | Built, by SocialFlow | Built, by SocialFlow |
| Token renewal | Built; works only if LinkedIn has approved the app for refresh tokens, otherwise reconnect about every 60 days | Not needed |
| Disconnect | Built | Built |
| Media, edit, delete, comments, analytics, search | No | No |
| Cost | No API charge found in this audit | Pay per use |
| Last live check | Never | Never |

The API reports the same limits per account at `GET /v1/accounts/:id/capabilities`, and analytics answers `not_found`.

**Parked fork.** It has adapters for Bluesky, Discord, Facebook, Google Business, Instagram, Lemmy, Mastodon, PeerTube,
PieFed, Pinterest, Pixelfed, Threads, TikTok and YouTube, as well as LinkedIn and X. Their state in this fork is
UNKNOWN. They are a source to port from, not a capability to advertise.
