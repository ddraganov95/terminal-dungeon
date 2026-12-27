package db

import (
	"context"
	"encoding/json"
	"fmt"
	"uuid"

	"terminal-dungeon/internal/game"
)

func (db *Database) FetchAchievementCatalog(ctx context.Context) ([]game.AchCatalogDTO, error) {
	const query = `SELECT achievement_id, code, title, description, requirements, is_global_announcement FROM achievements;`

	rows, err := db.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch achievements: %w", err)
	}
	defer rows.Close()

	var catalog []game.AchCatalogDTO

	for rows.Next() {
		var def game.AchCatalogDTO
		if err := rows.Scan(
			&def.ID,
			&def.Code,
			&def.Title,
			&def.Description,
			&def.Requirements,
			&def.IsGlobalAnnouncement,
		); err != nil {
			return nil, err
		}

		catalog = append(catalog, def)
	}

	return catalog, rows.Err()
}
func (db *Database) FetchPlayerProgress(ctx context.Context, userID uuid.UUID) ([]game.AchProgressDTO, error) {
	const query = `
    SELECT 
        a.achievement_id,
        a.code,
        pa.achievement_id IS NOT NULL AS is_unlocked,
        COALESCE(pap.current_progress, '{}'::jsonb) AS progress
    FROM achievements a
    LEFT JOIN player_achievements pa 
        ON a.achievement_id = pa.achievement_id AND pa.user_id = $1
    LEFT JOIN player_achievements_progress pap 
        ON a.achievement_id = pap.achievement_id AND pap.user_id = $1;
`

	rows, err := db.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch player achievement state: %w", err)
	}
	defer rows.Close()

	var dtoList []game.AchProgressDTO

	for rows.Next() {
		dto := game.AchProgressDTO{Progress: map[string]int64{}, MaxProgress: map[string]int64{}}
		var progressJSON []byte
		if err := rows.Scan(&dto.AchievementID, &dto.Code, &dto.IsUnlocked, &progressJSON); err != nil {
			return nil, err
		}

		_ = json.Unmarshal(progressJSON, &dto.Progress)
		dtoList = append(dtoList, dto)
	}

	return dtoList, rows.Err()
}
