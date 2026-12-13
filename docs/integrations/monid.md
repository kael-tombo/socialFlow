# Monid and Jev

2026-12-13. Status: **assessed, not integrated.** This adds to Banyan's
[assessment](https://github.com/kael-tombo/banyan/blob/docs/ecosystem-architecture/docs/ecosystem/MONID_ASSESSMENT.md)
of 2026-12-11, which left the source of the data as the open question.

## New evidence on where the data comes from

| Fact, from Monid's public pages | Where |
| --- | --- |
| Paid Reddit, TikTok and YouTube tools are supplied by `litescrape`, `apify`, `mrscraper` and `tikhub`; many are described as scrapers | `monid.ai/tools/{reddit,tiktok,youtube}.md` |
| The `litescrape` tools cover the same kinds of operation as the free ones, and `litescrape /youtube/channel` has the same list price ($0.00015) as `/free/youtube/channel` | Same pages; landing page |
| One listed Reddit tool states that it uses Reddit's official API. It is paid, and is not the free one | `reddit.md` |
| Monid passes on only the rights its providers give it, including the right to store results | Terms 4.2, 7.2 |

**Inference, not confirmed by Monid:** the free endpoints are scraped, not licensed. That conflicts with Banyan's rule of
official access only, and leaves the right to store and show the results unclear.

## Contract facts

- The published OpenAPI file describes the general API (57 paths) and has **no `/free/...` path**, so there is no
  published schema found for the free operations.
- The free tier is 50 calls an hour and 200 a day across the three platforms, and the landing page says paid endpoints
  are available beyond it. Whether that limit is per key or per account was not found. Errors use 429, with
  `Retry-After` documented in the API file.
- No Go client was found.

## Recommendation

Do not connect it to customer work. Ask Monid in writing (support@monid.ai) who supplies the free endpoints and whether
results may be stored and shown to customers. For YouTube, Banyan already uses the official API.

If the answer is acceptable, the work is a read-only Go client with a hard local quota that fails closed and never moves
to a paid endpoint by itself. It needs an API key and one recorded real response per operation before any code is written.

## Jev

The landing page presents Jev as a paid scoring step at $0.042 per million input tokens, from a provider named
`typesafe`. It is **not** part of the free tier. Scoring method, data source and reliability were not found. No
integration is proposed until something in the product consumes a creator score.
