# 9. Start the load balancer and bigger servers only on demand

2026-12-28 · [PR #34](https://github.com/ddraganov95/terminal-dungeon/pull/34)

## Situation

We wanted to show that the game can handle many players at once, with a load balancer and auto scaling. The one small server ([1](0001-one-small-server.md)) is enough for normal days, and the credits have to keep it running for months.

## Decision

The bigger setup is a separate CloudFormation stack that doesn't exist until someone presses a button on GitHub. It has a load balancer and one server, and adds a second when the CPU passes 50%.

- It holds no data, so it can be deleted at any time.
- It uses Spot servers, which AWS sells cheaper because it can take them back.
- A timer inside AWS deletes it after 1, 2 or 4 hours, even if GitHub is down.
- Players keep the same address. The small server passes them on.

## What we turned down

- **Leaving it on.** The load balancer alone costs about $17 a month and would have used up our spare credits in about a month.
- **Starting it on a schedule, or when the small server gets busy.** Both can be added later. A schedule pays for hours without players, and an automatic start would still make the first players wait several minutes.

## What it costs us

- About $0.10 an hour while it runs, and nothing otherwise.
- It doesn't start by itself. A sudden crowd would land on the small server.
- All traffic still enters through the small server, so it stays a single point of failure.
- Stopping it ends the games running on it.

In a load test, the live site ran 450 players at 33 frames a second with two bigger servers ([results](../../README.md#with-the-extra-servers)).
