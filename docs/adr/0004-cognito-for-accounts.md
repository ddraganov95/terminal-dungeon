# 4. Let Amazon Cognito handle accounts

2026-12-27 · [PR #19](https://github.com/ddraganov95/terminal-dungeon/pull/19)

## Situation

Logging in meant typing a name, so anyone could play as anyone. Real accounts mean emails, passwords and password resets, and we didn't want to be responsible for storing those.

## Decision

Amazon Cognito holds emails and passwords and shows the login pages, with email or Google. The game gets a user ID back and nothing else that it keeps. That ID is the player's `user_id` in our database.

Guests play with one click and no Cognito account. They aren't on the leaderboard and are deleted after about a week.

## What we turned down

- **Our own passwords.** More code, and a leak would be our fault. It wouldn't save money either: Cognito is [free for up to 10,000 active users a month](https://aws.amazon.com/cognito/pricing/), with no end date. That is far more than we need, since even the bigger setup ([9](0009-bigger-servers-on-demand.md)) ran 450 players at once.
- **A separate column for the Cognito ID.** The ID is already a UUID and never changes, so a second one would add nothing.
- **Accounts only.** Someone who opens the game from a portfolio should be able to play right away.

## What it costs us

- Players are tied to one Cognito user pool. Creating a new pool would give everyone a new ID and lose their progress, so the pool has deletion protection.
- Cognito treats email and Google logins as different people. A small Lambda function links them when the verified email is the same.
- Guests can't turn into full accounts yet.
