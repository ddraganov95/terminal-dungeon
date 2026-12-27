package db

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Migrate applies the pending migrations, each in its own transaction. Runs at
// the same time take turns through a Postgres advisory lock.
func (db *Database) Migrate(ctx context.Context) error {
	provider, err := db.migrationProvider()
	if err != nil {
		return err
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("failed to apply migrations: %w", err)
	}
	for _, r := range results {
		slog.Info("migration applied", "file", r.Source.Path, "duration_ms", r.Duration.Milliseconds())
	}
	slog.Info("database is up to date", "applied", len(results))
	return nil
}

// CheckMigrated returns an error if there are migrations to apply.
func (db *Database) CheckMigrated(ctx context.Context) error {
	provider, err := db.migrationProvider()
	if err != nil {
		return err
	}
	pending, err := provider.HasPending(ctx)
	if err != nil {
		return fmt.Errorf("failed to check for pending migrations: %w", err)
	}
	if pending {
		return errors.New(`the database has pending migrations, run "server migrate" first`)
	}
	return nil
}

func (db *Database) migrationProvider() (*goose.Provider, error) {
	files, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("failed to open embedded migrations: %w", err)
	}
	// Try for the lock every second, for up to a minute.
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 60))
	if err != nil {
		return nil, fmt.Errorf("failed to create migration lock: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(db.pool), files,
		goose.WithSessionLocker(locker))
	if err != nil {
		return nil, fmt.Errorf("failed to load migrations: %w", err)
	}
	return provider, nil
}
