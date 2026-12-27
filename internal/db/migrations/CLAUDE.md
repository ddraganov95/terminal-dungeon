# Migrations

[Goose](https://github.com/pressly/goose) SQL migrations, embedded in the binary. `server migrate` (`Migrate` in `internal/db/migrate.go`) applies the pending ones in number order, each in its own transaction, and records them in `goose_db_version`.

- Never edit, rename or delete a migration that is on `main`: databases that already ran it won't run it again. Add a new file instead.
- Name: the next number, five digits, then what it does, such as `00002_add_player_title.sql`. Start the file with `-- +goose Up`.
- Forward only: no `Down` sections. Fix a bad migration with a new one.
- **It must work with the previous version of the game**, which keeps running while a deploy migrates. Add columns with a default or as nullable. Rename or drop something only in a later deploy, once no running code uses it.
- Wrap anything with semicolons inside its body (functions, `DO` blocks) in `-- +goose StatementBegin` and `-- +goose StatementEnd`.
- To change a function, put the whole new version in a new migration with `CREATE OR REPLACE FUNCTION`. Changing its arguments or return type needs a `DROP FUNCTION`, which breaks the running version, so add a function under a new name instead.
- New or changed achievements are `INSERT` or `UPDATE` statements in a new migration. The server loads them at startup.
- `00001_baseline.sql` is written to be safe to repeat because it also adopts databases from before Goose. Later migrations don't need `IF NOT EXISTS`.

Check a change with `TEST_DB_NAME=... go test ./internal/db/`. Take an RDS snapshot before merging one that changes or removes existing data.
