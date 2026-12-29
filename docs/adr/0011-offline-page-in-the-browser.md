# 11. Keep the offline page in the browser

2026-12-29 · [PR #37](https://github.com/ddraganov95/terminal-dungeon/pull/37)

## Situation

During a deploy or an outage, players saw the browser's own error page. A server that is down can't send a nicer one, so it has to come from somewhere else.

## Decision

The browser saves a small offline page on the first visit, using a service worker, and shows it when the server doesn't answer. The page checks every 5 seconds and lets the player back in.

## What we turned down

- **CloudFront in front of the site, with the page in S3.** This was the first idea, and it would also reach people on their first visit. CloudFront itself would be free for our traffic, but it needs a domain whose DNS can point to it. Our free DuckDNS address can't, and there is no budget for a domain.
- **CloudFront's own address**, such as `d123.cloudfront.net`. It is free, but it would replace the address we already share and use for logins.

## What it costs us

- Nothing to run.
- Someone whose very first visit is during an outage still sees the browser's error.
- After changing the page, the number in `web/sw.js` has to go up, or browsers keep the old one.

If the project gets its own domain, CloudFront can serve the same page.
