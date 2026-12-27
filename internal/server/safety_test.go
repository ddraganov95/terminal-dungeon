package server

import (
	"context"
	"testing"
	"time"
	"uuid"

	"terminal-dungeon/internal/game"
)

// A panicking DB write must not stop the worker: later writes still run.
func TestDBWriteWorkerSurvivesPanickingTask(t *testing.T) {
	s := &Server{dbWriteChan: make(chan dbWriteTask, 4), dbWriteDone: make(chan struct{})}
	go s.dbWriteWorker()

	ran := make(chan struct{})
	s.enqueueDBWrite("panics", func(context.Context) error { panic("boom") })
	s.enqueueDBWrite("after panic", func(context.Context) error { close(ran); return nil })

	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("worker stopped after a panicking task")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.stopDBWrites(ctx)
	select {
	case <-s.dbWriteDone:
	default:
		t.Fatal("worker did not exit after the queue was drained")
	}
}

// Once shutdown has started, new writes are refused rather than panicking on
// a closed channel.
func TestEnqueueDBWriteRefusedAfterStop(t *testing.T) {
	s := &Server{dbWriteChan: make(chan dbWriteTask, 4), dbWriteDone: make(chan struct{})}
	go s.dbWriteWorker()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.stopDBWrites(ctx)

	s.enqueueDBWrite("late", func(context.Context) error { return nil })
	if len(s.dbWriteChan) != 0 {
		t.Fatalf("write queued after stop: len %d", len(s.dbWriteChan))
	}

	ran := false
	s.runAsync("late async", uuid.NewV7(), func(context.Context) error { ran = true; return nil })
	s.asyncWG.Wait()
	if ran {
		t.Fatal("async save started after stop")
	}
}

// Go stops the whole process when a map is read and written at the same time.
// Run with -race.
func TestFindGameWhileOthersJoin(t *testing.T) {
	s := &Server{activeGames: map[uuid.UUID]*game.Game{}, playerSessions: map[string]uuid.UUID{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			s.mu.Lock()
			s.playerSessions["bob"] = uuid.New()
			s.activeGames[uuid.New()] = nil
			s.mu.Unlock()
		}
	}()
	for range 1000 {
		s.FindGameByPlayerId("bob")
	}
	<-done
}

// The game loop reads GameChat, but it can itself be waiting for the listener.
func TestUnlockMessageDoesNotBlockOnFullGameChat(t *testing.T) {
	env := newTestEnv(t)
	bob := env.newClient("bob")
	env.srv.playerUsers["bob"] = bob.userID
	g := game.CreateGame(uuid.New(), env.srv.achievementCat)
	for range cap(g.GameChat) {
		g.GameChat <- "x"
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.srv.handleServerEvent(g, game.ServerEvent{
			Type: game.EventTypeAchievementUnlocked, PlayerID: "bob",
			Value:  g.AchievementEngine.BuildClientAchievementPayload("bob")[0].AchievementID.String(),
			Object: game.AchievementUnlockedPayload{Message: "unlocked"},
		})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		<-g.GameChat // let it finish
		t.Fatal("listener blocked on a full game chat")
	}
}
