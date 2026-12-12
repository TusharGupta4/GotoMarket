package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/db/gen"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// indiaCityRotationMaxN bounds Maps/Web fan-out per run (timeout-safe).
const indiaCityRotationMaxN = 4

// IndiaCityRotationPool returns a copy of the pan-India Tier-1/2/3 city rotation pool.
func IndiaCityRotationPool() []string {
	return append([]string(nil), indiaCityRotationPool...)
}

// IndiaCityRotationMaxN is the bounded per-run city batch size.
func IndiaCityRotationMaxN() int { return indiaCityRotationMaxN }

// cityRotationSettingsPrefix scopes durable pan-India cursor state in workspace_settings.
const cityRotationSettingsPrefix = "india_city_rotation:"

// CityRotationState is durable pan-India city coverage for (workspace, strategy, track).
// Stored as JSON in workspace_settings under CityRotationSettingsKey (RLS-isolated).
type CityRotationState struct {
	CityCursor    int      `json:"city_cursor"`
	VisitedCities []string `json:"visited_cities,omitempty"`
	CycleNumber   int      `json:"cycle_number,omitempty"`
	UpdatedAt     string   `json:"updated_at,omitempty"`
}

// normalizeStateScopeKey turns a canonical Indian state into a durable key segment.
func normalizeStateScopeKey(stateScope string) string {
	stateScope = strings.TrimSpace(stateScope)
	if stateScope == "" {
		return ""
	}
	if canon := searchprofile.CanonicalIndianState(stateScope); canon != "" {
		stateScope = canon
	}
	stateScope = strings.ToLower(stateScope)
	stateScope = strings.ReplaceAll(stateScope, " ", "_")
	stateScope = strings.ReplaceAll(stateScope, "&", "and")
	return stateScope
}

// CityRotationSettingsKey builds the workspace_settings key for a strategy/track pair.
// Optional stateScope yields india_city_rotation:{strategy}:{track}:{state} for
// state-level MajorCities rotation (isolated from the pan-India cursor).
// Empty strategyID uses "default" so exploratory India-wide jobs still rotate across runs.
func CityRotationSettingsKey(strategyID, track string, stateScope ...string) string {
	strategyID = strings.TrimSpace(strategyID)
	if strategyID == "" {
		strategyID = "default"
	}
	track = postintel.NormalizeTrack(track)
	if track == "" {
		track = postintel.TrackCustomer
	}
	key := cityRotationSettingsPrefix + strategyID + ":" + track
	if len(stateScope) > 0 {
		if sk := normalizeStateScopeKey(stateScope[0]); sk != "" {
			key += ":" + sk
		}
	}
	return key
}

// IsPanIndiaCityRotation reports whether discovery should use stateful city rotation
// (pan-India pool or state-scoped MajorCities). City-only overrides return false.
func IsPanIndiaCityRotation(track *searchprofile.SearchProfile, query string) bool {
	return resolveIndiaDiscovery(track, query).UsesRotation()
}

// IndiaDiscoveryStateScope returns the state key segment for durable rotation, or "".
func IndiaDiscoveryStateScope(track *searchprofile.SearchProfile, query string) string {
	scope := resolveIndiaDiscovery(track, query)
	if scope.Level == indiaGeoState {
		return scope.ResearchState
	}
	return ""
}

// ApplyCityRotationToResume overlays durable cursor/visited/cycle onto a job resume.
func ApplyCityRotationToResume(resume *DiscoveryResume, st CityRotationState) {
	if resume == nil {
		return
	}
	resume.CityCursor = st.CityCursor
	resume.VisitedCities = append([]string(nil), st.VisitedCities...)
	resume.CycleNumber = st.CycleNumber
}

// CityRotationFromResume snapshots resume fields into durable state.
func CityRotationFromResume(resume DiscoveryResume) CityRotationState {
	return CityRotationState{
		CityCursor:    resume.CityCursor,
		VisitedCities: append([]string(nil), resume.VisitedCities...),
		CycleNumber:   resume.CycleNumber,
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
}

// TargetStrategyIDFromDetails reads target_strategy_id from intent_details pins.
func TargetStrategyIDFromDetails(intentDetails string) string {
	if strings.TrimSpace(intentDetails) == "" {
		return ""
	}
	var root map[string]any
	if json.Unmarshal([]byte(intentDetails), &root) != nil {
		return ""
	}
	for _, key := range []string{"target_strategy_id", "strategy_id"} {
		if v, ok := root[key]; ok {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

// LoadCityRotationState reads durable rotation state (empty state on miss).
// Optional stateScope selects the state-scoped cursor key.
func LoadCityRotationState(ctx context.Context, tx pgx.Tx, workspaceID, strategyID, track string, stateScope ...string) (CityRotationState, error) {
	var st CityRotationState
	if tx == nil || strings.TrimSpace(workspaceID) == "" {
		return st, nil
	}
	key := CityRotationSettingsKey(strategyID, track, stateScope...)
	raw, err := gen.New(tx).GetWorkspaceSetting(ctx, gen.GetWorkspaceSettingParams{
		WorkspaceID: workspaceID,
		Key:         key,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("city_rotation: load: %w", err)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return st, nil
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return CityRotationState{}, fmt.Errorf("city_rotation: decode: %w", err)
	}
	return st, nil
}

// SaveCityRotationState upserts durable rotation state under workspace RLS.
func SaveCityRotationState(ctx context.Context, tx pgx.Tx, workspaceID, strategyID, track string, st CityRotationState, stateScope ...string) error {
	if tx == nil || strings.TrimSpace(workspaceID) == "" {
		return nil
	}
	if st.UpdatedAt == "" {
		st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	b, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("city_rotation: encode: %w", err)
	}
	key := CityRotationSettingsKey(strategyID, track, stateScope...)
	return gen.New(tx).UpsertWorkspaceSetting(ctx, gen.UpsertWorkspaceSettingParams{
		WorkspaceID: workspaceID,
		Key:         key,
		Value:       string(b),
	})
}

// CityRotationStore optionally persists pan-India / state-scoped city cursor across jobs.
type CityRotationStore interface {
	LoadCityRotation(ctx context.Context, strategyID, track, stateScope string) (CityRotationState, error)
	SaveCityRotation(ctx context.Context, strategyID, track, stateScope string, st CityRotationState) error
}

func (j *job) cityRotationScope() (strategyID, track string) {
	strategyID = TargetStrategyIDFromDetails(j.intentDetails)
	track = postintel.TrackFromIntentDetails(j.intentDetails)
	if track == "" {
		track = postintel.TrackFromProfile(j.profile)
	}
	return strategyID, track
}

func (j *job) loadIndiaCityRotation(ctx context.Context, stateScope string) {
	store, ok := j.ledger.(CityRotationStore)
	if !ok {
		return
	}
	strategyID, track := j.cityRotationScope()
	st, err := store.LoadCityRotation(ctx, strategyID, track, stateScope)
	if err != nil {
		return
	}
	// Empty durable state must not wipe a job-local resume (pause/resume).
	if st.CityCursor == 0 && len(st.VisitedCities) == 0 && st.CycleNumber == 0 {
		return
	}
	ApplyCityRotationToResume(&j.plan.Resume, st)
}

func (j *job) saveIndiaCityRotation(ctx context.Context, stateScope string) {
	store, ok := j.ledger.(CityRotationStore)
	if !ok {
		return
	}
	strategyID, track := j.cityRotationScope()
	_ = store.SaveCityRotation(ctx, strategyID, track, stateScope, CityRotationFromResume(j.plan.Resume))
}

func cityRotationCoverage(selected []string, before CursorSnapshot, resume DiscoveryResume, poolSize int) map[string]any {
	return map[string]any{
		"cities_selected":      append([]string(nil), selected...),
		"city_cursor_before":   before.CityCursor,
		"city_cursor_after":    resume.CityCursor,
		"visited_cities_count": len(resume.VisitedCities),
		"total_city_pool":      poolSize,
		"cycle_number":         resume.CycleNumber,
	}
}

// CursorSnapshot captures resume city fields before rotation.
type CursorSnapshot struct {
	CityCursor    int
	VisitedCities []string
	CycleNumber   int
}

func snapshotCityCursor(r DiscoveryResume) CursorSnapshot {
	return CursorSnapshot{
		CityCursor:    r.CityCursor,
		VisitedCities: append([]string(nil), r.VisitedCities...),
		CycleNumber:   r.CycleNumber,
	}
}
