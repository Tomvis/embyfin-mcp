package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// Jellyfin's backups are listed newest first with what each holds, one is made with the database always in it, and a restore is refused for a file
// the server does not keep, without confirm and while the server is busy, and otherwise waits for the server to go away and come back. Emby has none
// of it.
func TestServerBackups(t *testing.T) {
	t.Parallel()

	s := newPluginServer(t)
	s.jellyfin = true
	backups := []map[string]any{
		{"Path": "/config/data/backups/jellyfin-backup-1.zip", "DateCreated": "2026-01-01T00:00:00.0000000Z", "ServerVersion": "12.4.0", "Options": map[string]any{"Database": true, "Metadata": true}},
		{"Path": "/config/data/backups/jellyfin-backup-2.zip", "DateCreated": "2026-02-01T00:00:00.0000000Z", "ServerVersion": "12.4.0", "Options": map[string]any{"Database": true}},
		{"Path": "/config/data/backups/pictures-only.zip", "DateCreated": "2025-02-01T00:00:00.0000000Z", "Options": map[string]any{"Metadata": true}},
	}
	var asked []map[string]any
	var restored []string
	s.mux.HandleFunc("GET /Backup", func(w http.ResponseWriter, _ *http.Request) { writeJSON(t, w, backups) })
	s.mux.HandleFunc("POST /Backup/Create", func(w http.ResponseWriter, r *http.Request) {
		var options map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &options)
		asked = append(asked, options)
		// the second made in one second has the first one's name
		writeJSON(t, w, map[string]any{"Path": "/config/data/backups/jellyfin-backup-2.zip", "DateCreated": "2026-02-01T00:00:00.5000000Z", "Options": options})
	})
	s.mux.HandleFunc("POST /Backup/Restore", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ ArchiveFileName string }
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		restored, s.away = append(restored, body.ArchiveFileName), s.awayFor
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	reg := &registry{client: s.client(t), opts: Options{EnableWrite: true, EnableDelete: true}, settle: time.Millisecond}
	registerBackupTools(reg)
	cs := hostRegistry(t, reg)

	rows := objects(t, mustCall(t, cs, "server_backups", nil)["backups"], "backups")
	if len(rows) != 3 || rows[0]["file"] != "jellyfin-backup-2.zip" || !slices.Equal(texts(rows[1]["holds"]), []string{"database", "metadata"}) || rows[1]["path"] != "/config/data/backups/jellyfin-backup-1.zip" {
		t.Errorf("server_backups = %v", rows)
	}

	made := mustCall(t, cs, "server_backup_create", map[string]any{"subtitles": true})
	if len(asked) != 1 || !boolean(t, asked[0]["Database"], "Database") || !boolean(t, asked[0]["Subtitles"], "Subtitles") || boolean(t, asked[0]["Metadata"], "Metadata") || !strings.Contains(text(made["note"]), "replaced") || object(t, made["backup"], "backup")["file"] != "jellyfin-backup-2.zip" {
		t.Errorf("server_backup_create = %v, having asked for %v", made, asked)
	}

	s.playing = 1
	for want, args := range map[string]map[string]any{
		"keeps no backup named": {"file": "nope.zip", "confirm": true, "even_if_busy": true},
		"holds no database":     {"file": "pictures-only.zip", "confirm": true, "even_if_busy": true},
		"1 playing":             {"file": "jellyfin-backup-1.zip", "confirm": true},
		"without confirm=true":  {"file": "jellyfin-backup-1.zip", "even_if_busy": true},
	} {
		if msg := mustRefuse(t, cs, "server_backup_restore", args); !strings.Contains(msg, want) {
			t.Errorf("server_backup_restore %v = %q, want %q", args, msg, want)
		}
	}
	if len(restored) != 0 {
		t.Fatalf("a refused restore was sent: %v", restored)
	}

	s.playing = 0
	out := mustCall(t, cs, "server_backup_restore", map[string]any{"file": "jellyfin-backup-1.zip", "confirm": true})
	if !boolean(t, out["back"], "back") || !slices.Equal(restored, []string{"jellyfin-backup-1.zip"}) || object(t, out["restored"], "restored")["created"] != "2026-01-01T00:00:00.0000000Z" {
		t.Errorf("server_backup_restore = %v, having restored %v", out, restored)
	}

	// Emby: its backups are its plugin's
	emby := newPluginServer(t)
	ereg := &registry{client: emby.client(t), opts: Options{EnableWrite: true, EnableDelete: true}, settle: time.Millisecond}
	registerBackupTools(ereg)
	ecs := hostRegistry(t, ereg)
	for tool, args := range map[string]map[string]any{"server_backups": nil, "server_backup_create": nil, "server_backup_restore": {"file": "x.zip", "confirm": true}} {
		if msg := mustRefuse(t, ecs, tool, args); !strings.Contains(msg, "on Jellyfin alone") {
			t.Errorf("%s on Emby = %q", tool, msg)
		}
	}
}
