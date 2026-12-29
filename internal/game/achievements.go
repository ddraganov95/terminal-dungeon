package game

import (
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"

	"uuid"
)

// --- DTOs (Data Transfer Objects from DB) ---

type AchCatalogRequirement struct {
	TargetValue int64  `json:"target_value"`
	ReqType     string `json:"req_type"`
	GroupID     int    `json:"group_id"`
}

type AchCatalogDTO struct {
	Requirements         []AchCatalogRequirement `json:"requirements"`
	ID                   uuid.UUID               `json:"id"`
	Code                 string                  `json:"code"`
	Title                string                  `json:"title"`
	Description          string                  `json:"description"`
	IsGlobalAnnouncement bool                    `json:"is_global_announcement"`
}

type AchProgressDTO struct {
	AchievementID uuid.UUID        `json:"achievement_id"`
	Code          string           `json:"code"`
	MaxProgress   map[string]int64 `json:"max_progress"`
	Progress      map[string]int64 `json:"progress"`
	IsUnlocked    bool             `json:"is_unlocked"`
}

type AchievementView struct {
	AchievementID uuid.UUID        `json:"achievement_id"`
	Code          string           `json:"code"`
	Progress      map[string]int64 `json:"progress"`
	MaxProgress   map[string]int64 `json:"max_progress"`
	Title         string           `json:"title"`
	Description   string           `json:"description"`
	IsUnlocked    bool             `json:"is_unlocked"`
}

// --- Global Catalog Structs ---

type AchReqTarget struct {
	AchievementID uuid.UUID
	TargetValue   int64
	GroupID       int
	BitIndex      uint8
}

type AchievementDef struct {
	ID                   uuid.UUID
	Code                 string
	Title                string
	Description          string
	Groups               map[int]uint64 // each group's requirements as a bit mask
	SameGame             map[int]uint64 // the "game:" ones: always met, but their group starts again in every game
	MaxProgress          map[string]int64
	IsGlobalAnnouncement bool
}

type AchievementCatalog struct {
	Defs          map[uuid.UUID]*AchievementDef
	InvertedIndex map[string][]AchReqTarget
}

// BuildAchievementCatalog builds the shared read-only rulebook from AchCatalogDTOs
func BuildAchievementCatalog(defs []AchCatalogDTO) (*AchievementCatalog, error) {
	catalog := &AchievementCatalog{
		Defs:          make(map[uuid.UUID]*AchievementDef),
		InvertedIndex: make(map[string][]AchReqTarget),
	}

	for _, def := range defs {
		achDef := &AchievementDef{
			ID:                   def.ID,
			Code:                 def.Code,
			Title:                def.Title,
			Description:          def.Description,
			IsGlobalAnnouncement: def.IsGlobalAnnouncement,
			Groups:               make(map[int]uint64),
			SameGame:             make(map[int]uint64),
			MaxProgress:          make(map[string]int64),
		}

		groupBitCounters := make(map[int]uint8)

		for _, req := range def.Requirements {
			groupID := req.GroupID
			bitIndex := groupBitCounters[groupID]

			if bitIndex >= 64 {
				return nil, fmt.Errorf("achievement %s (%s) group %d exceeds 64 requirements", def.Code, def.ID, groupID)
			}

			achDef.MaxProgress[fmt.Sprintf("%d:%d", groupID, bitIndex)] = req.TargetValue

			catalog.InvertedIndex[req.ReqType] = append(catalog.InvertedIndex[req.ReqType], AchReqTarget{
				AchievementID: def.ID,
				GroupID:       groupID,
				BitIndex:      bitIndex,
				TargetValue:   req.TargetValue,
			})
			achDef.Groups[groupID] |= 1 << bitIndex
			if strings.HasPrefix(req.ReqType, "game:") {
				achDef.SameGame[groupID] |= 1 << bitIndex
			}
			groupBitCounters[groupID]++
		}

		catalog.Defs[def.ID] = achDef
	}

	slog.Debug("achievement catalog loaded", "definitions", len(catalog.Defs), "index_keys", len(catalog.InvertedIndex))

	return catalog, nil
}

// --- Runtime Engine Structs ---

type PlayerProgress struct {
	Counts     map[uuid.UUID]map[string]int64 // by achievement, then "group:bit"
	GroupMasks map[uuid.UUID]map[int]uint64   // requirements met so far
	Unlocked   map[uuid.UUID]bool
}

type AchievementEvent struct {
	PlayerIDs []string
	Key       string
	Amount    int64
}

type AchievementEngine struct {
	sync.Mutex      // guards playerSessions and everything in it
	catalog         *AchievementCatalog
	playerSessions  map[string]*PlayerProgress
	serverEventChan chan ServerEvent
	gameDestroyChan <-chan struct{}
}

func NewAchievementEngine(catalog *AchievementCatalog, destroyChan <-chan struct{}, serverEventChan chan ServerEvent) *AchievementEngine {
	return &AchievementEngine{
		catalog:         catalog,
		playerSessions:  make(map[string]*PlayerProgress),
		gameDestroyChan: destroyChan,
		serverEventChan: serverEventChan,
	}
}

func (e *AchievementEngine) LoadPlayerAchievements(playerID string, states []AchProgressDTO) {
	p := &PlayerProgress{
		Counts:     make(map[uuid.UUID]map[string]int64),
		GroupMasks: make(map[uuid.UUID]map[int]uint64),
		Unlocked:   make(map[uuid.UUID]bool),
	}
	for _, dto := range states {
		achDef, exists := e.catalog.Defs[dto.AchievementID]
		if !exists {
			continue
		}
		counts, masks := make(map[string]int64), maps.Clone(achDef.SameGame)
		p.Counts[achDef.ID], p.GroupMasks[achDef.ID] = counts, masks
		if dto.IsUnlocked {
			p.Unlocked[achDef.ID] = true
			continue
		}
		for key, count := range dto.Progress {
			var groupID, bitIndex int
			fmt.Sscanf(key, "%d:%d", &groupID, &bitIndex)
			if achDef.SameGame[groupID] != 0 {
				continue // from an earlier game
			}
			counts[key] = count
			if target, ok := achDef.MaxProgress[key]; ok && count >= target {
				masks[groupID] |= 1 << bitIndex
			}
		}
	}
	e.Lock()
	defer e.Unlock()
	e.playerSessions[playerID] = p
}

// PublishEvent counts the event before it returns, so a save that follows
// includes it.
func (e *AchievementEngine) PublishEvent(event AchievementEvent) {
	key := strings.ToLower(event.Key)
	for _, target := range e.catalog.InvertedIndex[key] {
		for _, playerID := range event.PlayerIDs {
			// Notify after the lock is released: the send can block while the
			// server listener is busy.
			if e.applyProgress(playerID, target, key, event.Amount) {
				e.onAchievementUnlocked(playerID, e.catalog.Defs[target.AchievementID])
			}
		}
	}
}

// applyProgress applies one event to the player's progress and reports whether
// it just unlocked the achievement.
func (e *AchievementEngine) applyProgress(playerID string, target AchReqTarget, eventKey string, amount int64) bool {
	e.Lock()
	defer e.Unlock()
	p, exists := e.playerSessions[playerID]
	if !exists {
		slog.Error("achievement player session not found", "player_id", playerID)
		return false
	}
	def := e.catalog.Defs[target.AchievementID]
	if p.Unlocked[def.ID] {
		return false
	}
	counts, masks := p.Counts[def.ID], p.GroupMasks[def.ID]
	if counts == nil { // it was not in the database when the player joined
		counts, masks = make(map[string]int64), maps.Clone(def.SameGame)
		p.Counts[def.ID], p.GroupMasks[def.ID] = counts, masks
	}
	reqKey := fmt.Sprintf("%d:%d", target.GroupID, target.BitIndex)

	var met bool
	isTime := strings.HasPrefix(eventKey, "time:")
	if isTime {
		counts[reqKey] = amount
		met = amount <= target.TargetValue
	} else {
		counts[reqKey] += amount
		met = counts[reqKey] >= target.TargetValue
		slog.Debug("achievement progress", "player_id", playerID, "achievement", def.Code,
			"group", target.GroupID, "bit", target.BitIndex, "progress", counts[reqKey], "target", target.TargetValue)
	}
	if met {
		masks[target.GroupID] |= 1 << target.BitIndex
		if masks[target.GroupID] == def.Groups[target.GroupID] {
			p.Unlocked[def.ID] = true
			return true
		}
	}
	if isTime { // the level is over, so the group starts again
		masks[target.GroupID] = def.SameGame[target.GroupID]
		groupPrefix := fmt.Sprintf("%d:", target.GroupID)
		maps.DeleteFunc(counts, func(key string, _ int64) bool { return strings.HasPrefix(key, groupPrefix) })
		slog.Debug("achievement group reset", "achievement", def.Code, "group", target.GroupID, "event", eventKey)
	}
	return false
}

type AchievementUnlockedPayload struct {
	Message              string
	IsGlobalAnnouncement bool
}

func (e *AchievementEngine) onAchievementUnlocked(playerID string, def *AchievementDef) {
	slog.Info("achievement unlocked", "player_id", playerID, "achievement", def.Code, "achievement_id", def.ID)
	select {
	case e.serverEventChan <- ServerEvent{
		Type:     EventTypeAchievementUnlocked,
		PlayerID: playerID,
		Value:    def.ID.String(),
		Object: AchievementUnlockedPayload{
			Message:              fmt.Sprintf("[Achievement]: %s unlocked %s!", playerID, def.Title),
			IsGlobalAnnouncement: def.IsGlobalAnnouncement,
		},
	}:
	case <-e.gameDestroyChan:
		// Game is gone and the server listener with it; don't block forever.
		slog.Warn("achievement unlock dropped, game destroyed", "achievement", def.Code, "player_id", playerID)
	}
}

// ExportPlayerProgress returns copies, because the caller saves them in the
// background.
func (e *AchievementEngine) ExportPlayerProgress(playerID string) []AchProgressDTO {
	e.Lock()
	defer e.Unlock()
	p, exists := e.playerSessions[playerID]
	if !exists {
		return nil
	}
	var dtoList []AchProgressDTO
	for achID, counts := range p.Counts {
		dtoList = append(dtoList, AchProgressDTO{
			AchievementID: achID,
			IsUnlocked:    p.Unlocked[achID],
			Progress:      maps.Clone(counts),
		})
	}
	return dtoList
}

func (e *AchievementEngine) BuildClientAchievementPayload(playerID string) []AchievementView {
	e.Lock()
	defer e.Unlock()
	p, exists := e.playerSessions[playerID]
	if !exists {
		p = &PlayerProgress{}
	}
	var viewList []AchievementView
	for _, def := range e.catalog.Defs {
		progress := make(map[string]int64)
		maps.Copy(progress, p.Counts[def.ID])
		viewList = append(viewList, AchievementView{
			AchievementID: def.ID,
			Code:          def.Code,
			Title:         def.Title,
			Description:   def.Description,
			IsUnlocked:    p.Unlocked[def.ID],
			Progress:      progress,
			MaxProgress:   def.MaxProgress,
		})
	}
	return viewList
}
