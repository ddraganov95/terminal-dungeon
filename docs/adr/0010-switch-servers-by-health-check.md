# 10. Switch to the bigger servers by health check, not by DNS

2026-12-28 · [PR #35](https://github.com/ddraganov95/terminal-dungeon/pull/35)

## Situation

Caddy on the small server has to notice when the bigger setup ([9](0009-bigger-servers-on-demand.md)) starts and stops. At first it looked up the load balancer's private name: if the name existed, players went there.

Our tests on the live site showed that DNS remembers too long:

- **Starting:** players stayed on the small server for about 6 minutes after the bigger one was ready, because "this name doesn't exist" was remembered.
- **Stopping:** the site was down for about 40 seconds once and about 4 minutes another time, because the old address was remembered.

## Decision

Caddy asks the load balancer every 2 seconds whether it answers. If it does, players go there, otherwise to the game on the small server. The name only says where to ask.

## What we turned down

- **DNS that forgets faster.** We tried it. It fixed the start, but the old address still came back for minutes after a stop.

## What it costs us

- Two small requests every 2 seconds, one to each side.
- Up to a few seconds of errors when the bigger setup stops. In a test that checked every 5 seconds, 5 of 624 requests failed.
