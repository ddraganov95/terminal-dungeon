# 5. Keep login sessions in the database

2026-12-27 · [PR #19](https://github.com/ddraganov95/terminal-dungeon/pull/19)

## Situation

After Cognito confirms who someone is, the game has to recognise them on every request. The old cookie simply contained the player's name, so it could be written by hand. We also wanted several servers later, and any of them may get the next request.

## Decision

The cookie holds a long random token. PostgreSQL stores a hash of it with the player's ID, for 7 days. Every server can check it, and logging out deletes it everywhere.

Cognito's own tokens are dropped after login.

## What we turned down

- **Sessions in the server's memory.** Players would be logged out by every deploy, and a second server wouldn't know them.

## What it costs us

- A database lookup for each request that needs a login. Playing doesn't, because the game connection is checked once when it opens.

Storing only the hash means that a leaked table can't be used to log in.
