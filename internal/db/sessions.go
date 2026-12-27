package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
)

const SessionLifetime = 7 * 24 * time.Hour

var ErrNoSession = errors.New("session not found or expired")

// SessionUser is who a session belongs to. PlayerID is empty until the player
// has picked a name.
type SessionUser struct {
	UserID   uuid.UUID
	PlayerID string
	IsGuest  bool
}

// CreateSession logs a user in and returns the token for the browser's cookie.
// Only its hash is stored, so a leaked table can't be used to log in.
func (db *Database) CreateSession(ctx context.Context, userID uuid.UUID) (string, error) {
	const query = `
	WITH login AS (
		UPDATE users SET last_login = CURRENT_TIMESTAMP WHERE user_id = $2
	)
	INSERT INTO sessions(token_hash, user_id, expires_at)
	VALUES ($1, $2, $3);
	`
	token := rand.Text()
	if _, err := db.pool.Exec(ctx, query, hashToken(token), userID, time.Now().Add(SessionLifetime)); err != nil {
		return "", fmt.Errorf("failed to create session: %w", err)
	}
	return token, nil
}

// FetchSession returns ErrNoSession if the token is unknown or expired.
func (db *Database) FetchSession(ctx context.Context, token string) (*SessionUser, error) {
	const query = `
	SELECT s.user_id, COALESCE(u.player_id, ''), COALESCE(u.is_guest, FALSE)
	FROM sessions s LEFT JOIN users u ON u.user_id = s.user_id
	WHERE s.token_hash = $1 AND s.expires_at > now();
	`
	var user SessionUser
	err := db.pool.QueryRow(ctx, query, hashToken(token)).Scan(&user.UserID, &user.PlayerID, &user.IsGuest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, fmt.Errorf("failed to fetch session: %w", err)
	}
	return &user, nil
}

func (db *Database) DeleteSession(ctx context.Context, token string) error {
	if _, err := db.pool.Exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", hashToken(token)); err != nil {
		return fmt.Errorf("failed to delete session: %w", err)
	}
	return nil
}

// CreateGuest creates a user named like Guest-48213.
func (db *Database) CreateGuest(ctx context.Context) (*UserRef, error) {
	const query = `
	INSERT INTO users(user_id, player_id, is_guest)
	VALUES ($1, $2, TRUE)
	ON CONFLICT DO NOTHING;
	`
	for range 20 { // the number may be taken by another guest
		guest := UserRef{UserID: uuid.New(), PlayerID: fmt.Sprintf("Guest-%d", 1000+mathrand.IntN(99000))} // #nosec G404 -- a display name, not a secret
		tag, err := db.pool.Exec(ctx, query, guest.UserID, guest.PlayerID)
		if err != nil {
			return nil, fmt.Errorf("failed to create guest: %w", err)
		}
		if tag.RowsAffected() == 1 {
			return &guest, nil
		}
	}
	return nil, errors.New("failed to create guest: no free name found")
}

// DeleteExpiredLogins removes expired sessions, and guests who can't come back.
// Guests are kept a day longer than a session lasts, so one is never deleted in
// the middle of a game.
func (db *Database) DeleteExpiredLogins(ctx context.Context) error {
	if _, err := db.pool.Exec(ctx, "DELETE FROM sessions WHERE expires_at < now()"); err != nil {
		return fmt.Errorf("failed to delete expired sessions: %w", err)
	}
	const query = `
	DELETE FROM users u
	WHERE u.is_guest AND u.created_at < $1
	  AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.user_id = u.user_id);
	`
	if _, err := db.pool.Exec(ctx, query, time.Now().Add(-SessionLifetime-24*time.Hour)); err != nil {
		return fmt.Errorf("failed to delete old guests: %w", err)
	}
	return nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
