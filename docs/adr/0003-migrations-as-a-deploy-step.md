# 3. Change the database with numbered migrations, before the deploy

2026-12-27 · [PR #18](https://github.com/ddraganov95/terminal-dungeon/pull/18)

## Situation

The server ran the whole database schema again at every start. That can add things, but it has no record of what already ran and no safe way to change or remove something.

## Decision

Changes are numbered SQL files, run once each by [Goose](https://github.com/pressly/goose). They are built into the server and applied by a separate command, `server migrate`.

- A deploy migrates first and replaces the game only if that worked.
- The server never changes the schema and refuses to start while a migration is pending.
- Migrations only go forward. A bad one is fixed by a new one.

## What we turned down

- **Migrating when the server starts.** With several servers, any of them could change the database at any moment, and a failed migration would take the game down instead of stopping the deploy.
- **Migrations that can be undone.** Undoing one can delete data players created since, and we would rarely test it.

## What it costs us

- The old version keeps running during a migration, so each one must work with it. Removing something takes two deploys: first stop using it, then drop it.
- After pulling new migrations, you have to run `server migrate` before the server starts.
- One more library.
