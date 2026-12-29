# 1. Run the live game on one small server

2026-12-27 · [PR #16](https://github.com/ddraganov95/terminal-dungeon/pull/16)

## Situation

The game needs to be online all the time, because it is a portfolio project that anyone may open. It runs on AWS credits that have to last for months.

## Decision

One `t3.micro` server runs the game in Docker Compose, with Caddy in front for HTTPS. The address is a free DuckDNS name. CloudFormation describes the server, and each merge to `main` that passes CI updates it.

## What we turned down

- **A load balancer with several servers, all the time.** We estimated $20 to $25 a month for the load balancer alone, about twice the price of the server, for traffic we don't have.
- **A bigger server (`t3.small`).** It would have used up the credits early.
- **Buying a domain.** The free name gives us a real HTTPS certificate, which the login needs.

## What it costs us

- About $12 a month for the server, its fixed IP address and its disk.
- If the server fails, the site is down until it is fixed.
- A deploy ends running games and interrupts the site for a few seconds.
- The free address can only point to an IP address, which later ruled out CloudFront ([11](0011-offline-page-in-the-browser.md)).

A load test later showed that this server runs 100 players at full speed.
