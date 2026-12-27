package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"terminal-dungeon/internal/db"
	"terminal-dungeon/internal/logging"
	"terminal-dungeon/internal/server"

	"github.com/joho/godotenv"
)

func main() {
	// Load .env first so LOG_LEVEL from the file is seen by logging.Setup.
	_ = godotenv.Load()
	logging.Setup()

	//Root signal context for the whole application lifetime
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal, restore default handling so a second Ctrl+C or
	// SIGTERM kills the process if shutdown hangs.
	go func() {
		<-ctx.Done()
		stop()
	}()

	// "server migrate" updates the database and exits. It is a separate step so
	// that a failed migration never takes down a running server.
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		if err := migrate(ctx); err != nil {
			slog.Error("migration failed", "error", err)
			os.Exit(1)
		}
		return
	}

	//Initialize container
	srv, err := server.NewServer(ctx)
	if err != nil {
		slog.Error("failed to initialize server", "error", err)
		os.Exit(1)
	}

	//Register routes
	srv.RegisterRoutes("./web")

	slog.Info("unnamed rpg game server starting")

	//Run hands over control and blocks until Ctrl+C triggers graceful exit
	if err := srv.Run(ctx); err != nil {
		slog.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
}

func migrate(ctx context.Context) error {
	database, err := db.NewDatabase()
	if err != nil {
		return err
	}
	defer database.Close()
	return database.Migrate(ctx)
}
