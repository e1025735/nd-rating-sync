//go:build !tinygo

package main

import (
	"encoding/json"
	"testing"

	scanner "github.com/e1025735/nd-rating-sync/internal/scanner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfig_Defaults(t *testing.T) {
	cfg := loadConfigFrom(mapGetter(map[string]string{}))

	assert.Equal(t, "0 * * * *", cfg.SyncSchedule)
	assert.True(t, cfg.IncrementalSync, "IncrementalSync should default to true")
	assert.Equal(t, "skip", cfg.DefaultHalfRatingAction)
	assert.Empty(t, cfg.Libraries)
}

func TestLoadConfig_HalfRatingActions(t *testing.T) {
	libs := []map[string]any{
		{"libraryId": "lib1", "users": []map[string]any{
			{"username": "alice", "half_rating_action": "inherit"},
			{"username": "bob", "half_rating_action": "round_up"},
			{"username": "carol", "half_rating_action": "round_down"},
		}},
	}
	raw, _ := json.Marshal(libs)
	cfg := loadConfigFrom(mapGetter(map[string]string{
		"libraries":                  string(raw),
		"default_half_rating_action": "round_up",
	}))

	users := cfg.Libraries[0].Users
	assert.Equal(t, "round_up", users[0].HalfRatingAction)
	assert.Equal(t, "round_up", users[1].HalfRatingAction)
	assert.Equal(t, "round_down", users[2].HalfRatingAction)
}

func TestLoadConfig_HalfRatingActionsRejectUndeclaredValues(t *testing.T) {
	for _, invalid := range []string{"up", "roundup", "ROUND_UP", " round_up "} {
		cfg := loadConfigFrom(mapGetter(map[string]string{
			"default_half_rating_action": invalid,
			"half_rating_action":         "round_down",
		}))
		assert.Equal(t, "skip", cfg.DefaultHalfRatingAction, "admin value %q", invalid)
	}

	libs := []map[string]any{
		{"libraryId": "lib1", "users": []map[string]any{
			{"username": "alice", "half_rating_action": "up"},
			{"username": "bob", "half_rating_action": "roundup"},
			{"username": "carol", "half_rating_action": "ROUND_DOWN"},
			{"username": "dave", "half_rating_action": " round_up "},
		}},
	}
	raw, _ := json.Marshal(libs)
	cfg := loadConfigFrom(mapGetter(map[string]string{
		"libraries":                  string(raw),
		"default_half_rating_action": "round_down",
	}))
	for i, user := range cfg.Libraries[0].Users {
		assert.Equal(t, "round_down", user.HalfRatingAction, "user index %d", i)
	}
}

func TestLoadConfig_IncrementalSync(t *testing.T) {
	for _, falsy := range []string{"false", "FALSE", "0", "no", "off"} {
		cfg := loadConfigFrom(mapGetter(map[string]string{"incremental_sync": falsy}))
		assert.False(t, cfg.IncrementalSync, "incremental_sync=%q should disable", falsy)
	}
	for _, truthy := range []string{"true", "1", "yes", "on", ""} {
		cfg := loadConfigFrom(mapGetter(map[string]string{"incremental_sync": truthy}))
		assert.True(t, cfg.IncrementalSync, "incremental_sync=%q should keep default", truthy)
	}
}

func TestLoadConfig_IncrementalSyncInvalidKeepsDefault(t *testing.T) {
	cfg := loadConfigFrom(mapGetter(map[string]string{"incremental_sync": "maybe"}))
	assert.True(t, cfg.IncrementalSync)
}

func TestLoadConfig_SyncSchedule(t *testing.T) {
	cfg := loadConfigFrom(mapGetter(map[string]string{"sync_schedule": "0 2 * * *"}))
	assert.Equal(t, "0 2 * * *", cfg.SyncSchedule)
}

func TestLoadConfig_SyncScheduleWhitespaceOnlyUsesDefault(t *testing.T) {
	cfg := loadConfigFrom(mapGetter(map[string]string{"sync_schedule": "   "}))
	assert.Equal(t, "0 * * * *", cfg.SyncSchedule)
}

func TestLoadConfig_Libraries(t *testing.T) {
	libs := []map[string]any{
		{
			"libraryId":   "lib1",
			"libraryName": "Main Library",
			"users": []map[string]any{
				{"username": "alice", "ratingTagOrder": []string{"WMP", "iTunes"}},
			},
		},
	}
	raw, err := json.Marshal(libs)
	require.NoError(t, err)

	cfg := loadConfigFrom(mapGetter(map[string]string{"libraries": string(raw)}))

	require.Len(t, cfg.Libraries, 1)
	lib := cfg.Libraries[0]
	assert.Equal(t, "lib1", lib.LibraryID)
	assert.Equal(t, "Main Library", lib.LibraryName)

	require.Len(t, lib.Users, 1)
	u := lib.Users[0]
	assert.Equal(t, "alice", u.Username)
	assert.Equal(t, []string{"WMP", "iTunes"}, u.RatingTagOrder)
}

func TestLoadConfig_SkipAlreadyRatedDefaultsTrue(t *testing.T) {
	libs := []map[string]any{
		{"libraryId": "lib1", "users": []map[string]any{{"username": "bob"}}},
	}
	raw, _ := json.Marshal(libs)
	cfg := loadConfigFrom(mapGetter(map[string]string{"libraries": string(raw)}))
	assert.True(t, cfg.Libraries[0].Users[0].SkipAlreadyRated)
}

func TestLoadConfig_SkipAlreadyRatedCanBeDisabled(t *testing.T) {
	libs := []map[string]any{
		{
			"libraryId": "lib1",
			"users":     []map[string]any{{"username": "carol", "skip_already_rated": "no"}},
		},
	}
	raw, _ := json.Marshal(libs)
	cfg := loadConfigFrom(mapGetter(map[string]string{"libraries": string(raw)}))
	assert.False(t, cfg.Libraries[0].Users[0].SkipAlreadyRated)
}

func TestLoadConfig_TristateStringValues(t *testing.T) {
	libs := []map[string]any{
		{
			"libraryId": "lib1",
			"users": []map[string]any{
				{"username": "carol", "skip_already_rated": "no", "trigger_user_scan": "yes", "clear_rating_if_untagged": "yes"},
			},
		},
	}
	raw, _ := json.Marshal(libs)
	cfg := loadConfigFrom(mapGetter(map[string]string{"libraries": string(raw)}))
	u := cfg.Libraries[0].Users[0]
	assert.False(t, u.SkipAlreadyRated, `"no" → false`)
	assert.True(t, u.ClearRatingIfUntagged, `"yes" → true`)
}

func TestLoadConfig_TristateInheritUsesPluginFallback(t *testing.T) {
	libs := []map[string]any{
		{"libraryId": "lib1", "users": []map[string]any{{"username": "carol", "skip_already_rated": "inherit"}}},
	}
	raw, _ := json.Marshal(libs)
	// No admin default set → "inherit" resolves to the plugin fallback (true).
	cfg := loadConfigFrom(mapGetter(map[string]string{"libraries": string(raw)}))
	assert.True(t, cfg.Libraries[0].Users[0].SkipAlreadyRated)
}

func TestLoadConfig_AdminDefaultStringAppliesToInheritUser(t *testing.T) {
	libs := []map[string]any{
		{"libraryId": "lib1", "users": []map[string]any{{"username": "carol"}}},
	}
	raw, _ := json.Marshal(libs)
	// User leaves skip_already_rated unset → admin default "no" applies.
	cfg := loadConfigFrom(mapGetter(map[string]string{
		"libraries":                  string(raw),
		"default_skip_already_rated": "no",
	}))
	assert.False(t, cfg.Libraries[0].Users[0].SkipAlreadyRated)
}

func TestLoadConfig_TagOrderDefaultWhenEmpty(t *testing.T) {
	libs := []map[string]any{
		{
			"libraryId": "lib1",
			"users":     []map[string]any{{"username": "dave", "ratingTagOrder": []string{}}},
		},
	}
	raw, _ := json.Marshal(libs)
	cfg := loadConfigFrom(mapGetter(map[string]string{"libraries": string(raw)}))
	assert.Equal(t, scanner.DefaultTagOrder, cfg.Libraries[0].Users[0].RatingTagOrder)
}

func TestLoadConfig_InvalidLibrariesJSONKeepsEmptySlice(t *testing.T) {
	cfg := loadConfigFrom(mapGetter(map[string]string{"libraries": "not valid json"}))
	assert.Empty(t, cfg.Libraries)
}

func TestLoadConfig_MultipleLibrariesAndUsers(t *testing.T) {
	libs := []map[string]any{
		{"libraryId": "lib1", "users": []map[string]any{{"username": "alice"}, {"username": "bob"}}},
		{"libraryId": "lib2", "users": []map[string]any{{"username": "carol"}}},
	}
	raw, _ := json.Marshal(libs)
	cfg := loadConfigFrom(mapGetter(map[string]string{"libraries": string(raw)}))

	require.Len(t, cfg.Libraries, 2)
	assert.Len(t, cfg.Libraries[0].Users, 2)
	assert.Len(t, cfg.Libraries[1].Users, 1)
}

func TestLoadConfigFrom_IsParallelSafe(t *testing.T) {
	// Two parallel subtests with disjoint configs prove there is no global state.
	t.Run("a", func(t *testing.T) {
		t.Parallel()
		cfg := loadConfigFrom(mapGetter(map[string]string{"sync_schedule": "0 1 * * *"}))
		assert.Equal(t, "0 1 * * *", cfg.SyncSchedule)
	})
	t.Run("b", func(t *testing.T) {
		t.Parallel()
		cfg := loadConfigFrom(mapGetter(map[string]string{"sync_schedule": "0 2 * * *"}))
		assert.Equal(t, "0 2 * * *", cfg.SyncSchedule)
	})
}

// mapGetter returns a configGetter closure over a local map. Used by tests
// to feed loadConfigFrom and the *With variants without touching globals.
func mapGetter(m map[string]string) configGetter {
	return func(key string) (string, bool) {
		v, ok := m[key]
		return v, ok
	}
}
