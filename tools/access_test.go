package tools

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// keyServer is a canned server with four API keys - this program's own, two made under one name and one more - that makes a key when told to, and
// drops one.
func keyServer(t *testing.T, jellyfin bool) *fakeServer {
	t.Helper()

	s := newFakeServer(t)
	s.jellyfin = jellyfin
	var mu sync.Mutex
	keys := []map[string]any{
		{"AccessToken": "k", "AppName": "embyfin-mcp", "DateCreated": "2026-01-01T00:00:00.0000000Z", "DeviceId": 2},
		{"AccessToken": "secret-key-aaaa", "AppName": "Backup", "DateCreated": "2026-02-01T00:00:00.0000000Z", "DeviceId": 2},
		{"AccessToken": "secret-key-bbbb", "AppName": "Backup", "DateCreated": "2026-03-01T00:00:00.0000000Z", "DeviceId": 2},
		{"AccessToken": "secret-key-cccc", "AppName": "Old script", "DateCreated": "2026-04-01T00:00:00.0000000Z", "DateLastActivity": "2026-05-01T00:00:00.0000000Z", "DeviceId": 2},
	}
	if jellyfin {
		for _, k := range keys {
			k["DeviceId"] = ""
		}
	}
	s.mux.HandleFunc("GET /Auth/Keys", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		writeJSON(t, w, map[string]any{"Items": keys, "TotalRecordCount": len(keys)})
	})
	drop := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		keys = slices.DeleteFunc(keys, func(k map[string]any) bool { return k["AccessToken"] == r.PathValue("key") })
		w.WriteHeader(http.StatusNoContent)
	}
	s.mux.HandleFunc("POST /Auth/Keys", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		app := r.URL.Query().Get("App") + r.URL.Query().Get("app")
		if app != "Deaf" {
			keys = append(keys, map[string]any{"AccessToken": "secret-key-new-" + app, "AppName": app, "DateCreated": "2026-06-01T00:00:00.0000000Z", "DeviceId": keys[0]["DeviceId"]})
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("POST /Auth/Keys/{key}/Delete", drop)
	s.mux.HandleFunc("DELETE /Auth/Keys/{key}", drop)

	return s
}

// server_keys lists each key by what it was made for and never shows a key, and server_key_revoke ends the one named: not this program's own, not one
// of two that share a name until told which, and not without confirm.
func TestServerKeys(t *testing.T) {
	t.Parallel()

	for _, jellyfin := range []bool{false, true} {
		s := keyServer(t, jellyfin)
		cs := session(t, s, Options{EnableWrite: true, EnableDelete: true})

		out := mustCall(t, cs, "server_keys", nil)
		rows := objects(t, out["keys"], "keys")
		if len(rows) != 4 || !boolean(t, rows[0]["own"], "own") || rows[1]["own"] != nil || rows[3]["app"] != "Old script" || rows[3]["created"] != "2026-04-01T00:00:00.0000000Z" {
			t.Errorf("jellyfin %v: server_keys = %v", jellyfin, out)
		}
		if raw, err := json.Marshal(out); err != nil || strings.Contains(string(raw), "secret-key") {
			t.Errorf("jellyfin %v: server_keys shows a key: %s", jellyfin, raw)
		}

		for want, args := range map[string]map[string]any{
			"this program reads the server with": {"app": "embyfin-mcp", "confirm": true},
			"2 keys were made under":             {"app": "backup", "confirm": true},
			"without confirm=true":               {"app": "Old script"},
			"has no key made under":              {"app": "Nobody", "confirm": true},
		} {
			if msg := mustRefuse(t, cs, "server_key_revoke", args); !strings.Contains(msg, want) || !strings.Contains(msg, "othing was changed") || strings.Contains(msg, "secret-key") {
				t.Errorf("jellyfin %v: server_key_revoke %v = %q, want %q and no key", jellyfin, args, msg, want)
			}
		}
		if len(s.requests("/Auth/Keys/secret-key-cccc/Delete"))+len(s.requests("/Auth/Keys/secret-key-cccc")) != 0 {
			t.Errorf("jellyfin %v: a refused call revoked a key", jellyfin)
		}

		if raw, err := json.Marshal(mustCall(t, cs, "server_key_revoke", map[string]any{"app": "Backup", "created": "2026-03-01T00:00:00.0000000Z", "confirm": true})); err != nil || strings.Contains(string(raw), "secret-key") || !strings.Contains(string(raw), "2026-03-01") {
			t.Errorf("jellyfin %v: server_key_revoke = %s", jellyfin, raw)
		}
		sent := s.requests("/Auth/Keys/secret-key-bbbb/Delete")
		if jellyfin {
			sent = s.requests("/Auth/Keys/secret-key-bbbb")
		}
		if len(sent) != 1 || len(objects(t, mustCall(t, cs, "server_keys", nil)["keys"], "keys")) != 3 {
			t.Errorf("jellyfin %v: the second Backup key was not the one revoked: %v", jellyfin, sent)
		}
	}
}

// server_key_create makes a key under a name and shows it, the one place a key is shown: not under no name, not under a name a key already has, and
// it says so when the server answers yes and lists no new key.
func TestServerKeyCreate(t *testing.T) {
	t.Parallel()

	for _, jellyfin := range []bool{false, true} {
		s := keyServer(t, jellyfin)
		cs := session(t, s, Options{EnableWrite: true})

		for want, args := range map[string]map[string]any{
			"give the name":    {"app": "  "},
			"is already named": {"app": "old SCRIPT"},
			"lists no new key": {"app": "Deaf"},
		} {
			if msg := mustRefuse(t, cs, "server_key_create", args); !strings.Contains(msg, want) || strings.Contains(msg, "secret-key") {
				t.Errorf("jellyfin %v: server_key_create %v = %q, want %q and no key", jellyfin, args, msg, want)
			}
		}
		if sent := s.requests("/Auth/Keys"); slices.ContainsFunc(sent, func(r request) bool { return r.Method == http.MethodPost && !strings.Contains(r.Query, "Deaf") }) {
			t.Errorf("jellyfin %v: a refused call made a key: %v", jellyfin, sent)
		}

		out := mustCall(t, cs, "server_key_create", map[string]any{"app": " Zzyzx Reader "})
		if out["key"] != "secret-key-new-Zzyzx Reader" || out["app"] != "Zzyzx Reader" || out["created"] != "2026-06-01T00:00:00.0000000Z" || !strings.Contains(text(out["note"]), "not shown again") {
			t.Errorf("jellyfin %v: server_key_create = %v", jellyfin, out)
		}
		if raw, err := json.Marshal(mustCall(t, cs, "server_keys", nil)); err != nil || strings.Contains(string(raw), "secret-key") || !strings.Contains(string(raw), "Zzyzx Reader") {
			t.Errorf("jellyfin %v: server_keys after = %s", jellyfin, raw)
		}
	}
}

// server_device_delete forgets the device named by id or by a name one device alone has, and refuses the device Emby files its keys under, a name two
// devices share, and a call without confirm.
func TestServerDeviceDelete(t *testing.T) {
	t.Parallel()

	s := keyServer(t, false)
	var mu sync.Mutex
	devices := []map[string]any{
		{"Id": "2", "Name": "server", "AppName": "embyfin-mcp"},
		{"Id": "7", "Name": "Lounge TV", "AppName": "Zzyzx Player", "AppVersion": "1.2", "LastUserName": "Quux"},
		{"Id": "8", "Name": "Phone", "AppName": "Zzyzx Mobile", "LastUserName": "Quux"},
		{"Id": "9", "Name": "phone", "AppName": "Zzyzx Mobile", "LastUserName": "Corge"},
	}
	s.mux.HandleFunc("GET /Devices", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		writeJSON(t, w, map[string]any{"Items": devices, "TotalRecordCount": len(devices)})
	})
	s.mux.HandleFunc("DELETE /Devices", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		devices = slices.DeleteFunc(devices, func(d map[string]any) bool { return d["Id"] == r.URL.Query().Get("Id") })
		w.WriteHeader(http.StatusNoContent)
	})
	cs := session(t, s, Options{EnableWrite: true, EnableDelete: true})

	if rows := objects(t, mustCall(t, cs, "server_devices", nil)["devices"], "devices"); len(rows) != 4 || rows[1]["id"] != "7" || rows[1]["app"] != "Zzyzx Player 1.2" {
		t.Errorf("server_devices = %v", rows)
	}
	for want, args := range map[string]map[string]any{
		"files its API keys under": {"device": "2", "confirm": true},
		"2 devices are named":      {"device": "Phone", "confirm": true},
		"without confirm=true":     {"device": "lounge tv"},
		"lists no device":          {"device": "Kitchen", "confirm": true},
	} {
		if msg := mustRefuse(t, cs, "server_device_delete", args); !strings.Contains(msg, want) || !strings.Contains(msg, "othing was changed") {
			t.Errorf("server_device_delete %v = %q, want %q", args, msg, want)
		}
	}
	if len(s.requests("/Devices")) == 0 || slices.ContainsFunc(s.requests("/Devices"), func(r request) bool { return r.Method == http.MethodDelete }) {
		t.Error("a refused call forgot a device")
	}

	out := mustCall(t, cs, "server_device_delete", map[string]any{"device": "Lounge TV", "confirm": true})
	if gone, ok := out["deleted"].(map[string]any); !ok || gone["id"] != "7" || gone["last_user"] != "Quux" {
		t.Errorf("server_device_delete = %v", out)
	}
	if out := mustCall(t, cs, "server_device_delete", map[string]any{"device": "9", "confirm": true}); out["deleted"] == nil || len(objects(t, mustCall(t, cs, "server_devices", nil)["devices"], "devices")) != 2 {
		t.Errorf("server_device_delete by id = %v", out)
	}
}
