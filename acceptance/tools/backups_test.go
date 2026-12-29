//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"

	"github.com/katbyte/embyfin-mcp/lib/testenv"
)

// A backup is made, listed and put back, on Jellyfin: an account made after the backup is gone once the server is back with what the backup holds,
// and the accounts from before it are still there. Without confirm nothing is restored. Emby's backups are its plugin's, and each tool says so.
func TestABackupIsMadeAndPutBack(t *testing.T) {
	if !isJellyfin() {
		for tool, args := range map[string]map[string]any{"server_backups": nil, "server_backup_create": nil, "server_backup_restore": {"file": "x.zip", "confirm": true}} {
			if msg := suite.CallErr(t, tool, args); !strings.Contains(msg, "on Jellyfin alone") {
				t.Errorf("%s on Emby = %q", tool, msg)
			}
		}

		return
	}
	const later = "zzyzxlater"
	password := os.Getenv("EMBYFIN_TEST_PASSWORD")
	if password == "" {
		t.Skip("EMBYFIN_TEST_PASSWORD is not set")
	}
	accounts := func() []string {
		users := acctest.Rows(t, suite.Call(t, "user_list", nil)["users"], "users")
		names := make([]string, 0, len(users))
		for _, u := range users {
			names = append(names, acctest.Str(u["name"]))
		}
		slices.Sort(names)

		return names
	}
	before := accounts()

	made := acctest.Object(t, suite.Call(t, "server_backup_create", nil)["backup"], "backup")
	file := acctest.Str(made["file"])
	if file == "" || !slices.Equal(acctest.Texts(made["holds"]), []string{"database"}) || acctest.Str(made["created"]) == "" {
		t.Fatalf("server_backup_create = %v", made)
	}
	// the file is the test's own, on the server's disk
	if testenv.DataDir() != "" {
		t.Cleanup(func() {
			_ = os.Remove(filepath.Join(filepath.Dir(testenv.DataDir()), "config", "data", "backups", file))
		})
	}
	if listed := acctest.Rows(t, suite.Call(t, "server_backups", nil)["backups"], "backups"); len(listed) == 0 || acctest.Str(listed[0]["file"]) != file || acctest.Str(listed[0]["path"]) != acctest.Str(made["path"]) {
		t.Fatalf("server_backups = %v, want the backup just made first", listed)
	}

	// what the server takes in after the backup
	suite.Call(t, "user_create", map[string]any{"name": later, "password": password})
	t.Cleanup(func() {
		if slices.Contains(accounts(), later) {
			suite.Call(t, "user_delete", map[string]any{"user": later, "confirm": true})
		}
	})
	if !slices.Contains(accounts(), later) {
		t.Fatalf("the account made after the backup is not listed: %v", accounts())
	}

	if msg := suite.CallErr(t, "server_backup_restore", map[string]any{"file": file, "even_if_busy": true}); !strings.Contains(msg, "without confirm=true") || !slices.Contains(accounts(), later) {
		t.Errorf("server_backup_restore without confirm = %q, and the accounts are then %v", msg, accounts())
	}
	if msg := suite.CallErr(t, "server_backup_restore", map[string]any{"file": "zzyzx-no-such-backup.zip", "confirm": true, "even_if_busy": true}); !strings.Contains(msg, "keeps no backup named") {
		t.Errorf("restoring a backup the server does not keep = %q", msg)
	}

	out := suite.Call(t, "server_backup_restore", map[string]any{"file": file, "confirm": true, "even_if_busy": true})
	if !acctest.BoolOf(out["back"]) || acctest.Str(out["server_version"]) == "" || acctest.Str(acctest.Object(t, out["restored"], "restored")["file"]) != file {
		t.Fatalf("server_backup_restore = %v", out)
	}
	// a server that has just started gives up on the plugin catalogue for a while, as after any restart
	awaitCatalogue()
	if after := accounts(); !slices.Equal(after, before) {
		t.Errorf("the accounts after the restore = %v, want those from before the backup: %v", after, before)
	}
}
