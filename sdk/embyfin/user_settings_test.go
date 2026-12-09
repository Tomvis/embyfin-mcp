package embyfin

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Every account's settings come back as the server sent them, a setting the typed model does not know included, on the route each server lists
// its accounts on. A setting with no value and the account's PIN are left out.
func TestUserSettingsAreTheServersOwn(t *testing.T) {
	t.Parallel()

	const accounts = `[{"Id":"u1","Name":"root","Policy":{"IsAdministrator":true,"SimultaneousStreamLimit":2,"EnabledFolders":[],"PolicyFromANewerServer":"plugh","NotSet":null},"Configuration":{"SubtitleMode":"Smart","ProfilePin":"1234","PreferenceFromANewerServer":true}},{"Id":"u2","Name":"alice"}]`
	want := []UserSettings{
		{ID: "u1", Name: "root", Policy: map[string]any{"IsAdministrator": true, "SimultaneousStreamLimit": json.Number("2"), "EnabledFolders": []any{}, "PolicyFromANewerServer": "plugh"}, Configuration: map[string]any{"SubtitleMode": "Smart", "PreferenceFromANewerServer": true}},
		{ID: "u2", Name: "alice", Policy: map[string]any{}, Configuration: map[string]any{}},
	}

	for backend, routes := range map[Backend]map[string]route{
		Emby:     {"GET /Users/Query": ok(`{"Items":` + accounts + `,"TotalRecordCount":2}`)},
		Jellyfin: {"GET /Users": ok(accounts)},
	} {
		c, _ := newFake(t, backend, routes)
		got, err := c.UserSettings(t.Context())
		if err != nil {
			t.Fatalf("%s: %v", backend, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: UserSettings = %v\nwant %v", backend, got, want)
		}
	}

	c, _ := newFake(t, Emby, map[string]route{"GET /Users/Query": ok(`["not accounts"]`)})
	if _, err := c.UserSettings(t.Context()); err == nil {
		t.Error("an answer that is not a list of accounts was read as one")
	}
}
