# 2. Keep the data in a managed database

2026-12-27 · [PR #16](https://github.com/ddraganov95/terminal-dungeon/pull/16)

## Situation

The first version ran PostgreSQL on the game server's own disk. Some changes to the CloudFormation template, such as a new system image, make AWS replace the server, and the data would have stayed behind on the old one.

## Decision

PostgreSQL runs on Amazon RDS, in the smallest size. It has deletion protection and accepts connections only from the game's servers. The game server holds no data and can be replaced at any time.

We did this before the first merge of the AWS setup, while there was almost nothing to move.

## What we turned down

- **PostgreSQL on the server, with a lock against replacing it and nightly backups.** It is free, but losing the disk would lose up to a day of progress, and moving to a new server would stay a careful manual job.

## What it costs us

- About $14 a month, more than the game server itself.
- Automatic backups go back only 1 day, because the AWS Free plan refuses more. We take a snapshot by hand before risky changes.

It also made several servers possible, since they can all use the same database ([8](0008-servers-pass-players-on.md)).
