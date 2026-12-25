//go:build acceptance

package tools_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/embyfin-mcp/lib/testenv"
	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// installedPlugin is one plugin as server_plugins lists it, or nil when it is not installed.
func installedPlugin(t *testing.T, name string) map[string]any {
	t.Helper()

	for _, p := range acctest.Rows(t, suite.Call(t, "server_plugins", nil)["plugins"], "plugins") {
		if acctest.Str(p["name"]) == name {
			return p
		}
	}

	return nil
}

// versionsKept is every version of a plugin server_plugins lists: Jellyfin lists one it has set aside beside the one it runs.
func versionsKept(t *testing.T, name string) []map[string]any {
	t.Helper()

	var kept []map[string]any
	for _, p := range acctest.Rows(t, suite.Call(t, "server_plugins", nil)["plugins"], "plugins") {
		if acctest.Str(p["name"]) == name {
			kept = append(kept, p)
		}
	}

	return kept
}

// restartServer restarts the server through the tool and has it seen to go away and come back.
func restartServer(t *testing.T) map[string]any {
	t.Helper()

	out := suite.Call(t, "server_restart", map[string]any{"even_if_busy": true})
	if !acctest.BoolOf(out["restarted"]) || acctest.BoolOf(out["pending_restart"]) || acctest.Str(out["server_version"]) == "" {
		t.Fatalf("server_restart = %v", out)
	}

	return out
}

// awaitCatalogue waits for the server to answer with its catalogue: one that could not reach it as it started gives up on that host for half a
// minute.
func awaitCatalogue() {
	for range 20 {
		if _, err := suite.Invoke("plugin_catalog", map[string]any{"limit": 1}); err == nil {
			return
		}
		time.Sleep(3 * time.Second)
	}
}

// What the server's catalogue offers is listed against what is installed, and one plugin's versions are given newest first.
func TestPluginCatalog(t *testing.T) {
	awaitCatalogue()

	out := suite.Call(t, "plugin_catalog", map[string]any{"limit": 500})
	offered := acctest.Rows(t, out["plugins"], "plugins")
	if acctest.Str(out["backend"]) != string(backend) || len(offered) < 10 || acctest.Num(t, out["total"], "total") != len(offered) || acctest.Num(t, out["matched"], "matched") != len(offered) {
		t.Fatalf("plugin_catalog: backend %v, total %v, matched %v, %d plugins", out["backend"], out["total"], out["matched"], len(offered))
	}
	var installed int
	for _, p := range offered {
		if acctest.Str(p["name"]) == "" || acctest.Str(p["id"]) == "" {
			t.Errorf("a plugin with no name or no id: %v", p)
		}
		if acctest.Str(p["installed"]) != "" {
			installed++
		}
		if acctest.BoolOf(p["update"]) && acctest.Str(p["installed"]) == acctest.Str(p["newest"]) {
			t.Errorf("an update to the version installed: %v", p)
		}
	}

	// Emby's catalogue has the plugins it came with, and Jellyfin's has none of its own
	have := acctest.Rows(t, suite.Call(t, "server_plugins", nil)["plugins"], "plugins")
	if isJellyfin() {
		if installed != 0 || len(acctest.Texts(out["not_offered"])) != len(have) {
			t.Errorf("of %d installed the catalogue has %d and not_offered names %v", len(have), installed, out["not_offered"])
		}
	} else if installed != len(have) || out["not_offered"] != nil {
		t.Errorf("of %d installed the catalogue has %d, and not_offered names %v", len(have), installed, out["not_offered"])
	}

	only := suite.Call(t, "plugin_catalog", map[string]any{"only": "installed"})
	if acctest.Num(t, only["matched"], "matched") != installed || acctest.Num(t, only["total"], "total") != len(offered) {
		t.Errorf("only=installed: matched %v of %v, want %d of %d", only["matched"], only["total"], installed, len(offered))
	}
	for _, p := range acctest.Rows(t, suite.Call(t, "plugin_catalog", map[string]any{"only": "updates"})["plugins"], "plugins") {
		if !acctest.BoolOf(p["update"]) || acctest.Str(p["installed"]) == "" {
			t.Errorf("only=updates lists %v", p)
		}
	}

	name := acctest.Str(offered[0]["name"])
	one := suite.Call(t, "plugin_catalog", map[string]any{"plugin": strings.ToUpper(name)})
	rows := acctest.Rows(t, one["plugins"], "plugins")
	if len(rows) != 1 || acctest.Str(rows[0]["name"]) != name {
		t.Fatalf("plugin=%s = %v", name, one)
	}
	if versions := acctest.Rows(t, rows[0]["versions"], "versions"); len(versions) == 0 || acctest.Str(versions[0]["version"]) == "" {
		t.Errorf("%s has no versions: %v", name, rows[0])
	}
	if msg := suite.CallErr(t, "plugin_catalog", map[string]any{"plugin": "no such plugin"}); !strings.Contains(msg, "no plugin named") {
		t.Errorf("a plugin the catalogue lacks = %q", msg)
	}
}

// A plugin's settings are read, one is changed and read back, and it is put back as it was.
func TestPluginSettings(t *testing.T) {
	var plugin, without string
	for _, p := range acctest.Rows(t, suite.Call(t, "server_plugins", nil)["plugins"], "plugins") {
		switch {
		case acctest.BoolOf(p["has_settings"]) && plugin == "":
			plugin = acctest.Str(p["name"])
		case !acctest.BoolOf(p["has_settings"]) && without == "":
			without = acctest.Str(p["name"])
		}
	}
	if plugin == "" {
		t.Fatal("no installed plugin keeps settings with the server")
	}

	out := suite.Call(t, "plugin_config", map[string]any{"plugin": plugin})
	settings := acctest.Object(t, out["settings"], "settings")
	var name string
	var was bool
	for k, v := range settings {
		if on, ok := v.(bool); ok && (name == "" || k < name) {
			name, was = k, on
		}
	}
	if name == "" {
		t.Fatalf("%s has no switch among its settings: %v", plugin, settings)
	}

	suite.PutBack(t, "plugin_config_edit", map[string]any{"plugin": plugin, "set": map[string]any{name: was}})
	edited := suite.Call(t, "plugin_config_edit", map[string]any{"plugin": plugin, "set": map[string]any{name: !was}})
	changed := acctest.Rows(t, edited["changed"], "changed")
	if len(changed) != 1 || acctest.Str(changed[0]["setting"]) != name || acctest.BoolOf(changed[0]["before"]) != was || acctest.BoolOf(changed[0]["after"]) == was {
		t.Fatalf("plugin_config_edit = %v", edited)
	}
	now := acctest.Object(t, suite.Call(t, "plugin_config", map[string]any{"plugin": plugin})["settings"], "settings")
	if acctest.BoolOf(now[name]) == was || len(now) != len(settings) {
		t.Errorf("after the change %s = %v among %d settings, was %v among %d", name, now[name], len(now), was, len(settings))
	}
	if again := suite.Call(t, "plugin_config_edit", map[string]any{"plugin": plugin, "set": map[string]any{name: !was}}); len(acctest.Rows(t, again["changed"], "changed")) != 0 || len(acctest.Texts(again["unchanged"])) != 1 {
		t.Errorf("the same change again = %v", again)
	}

	for set, want := range map[string]string{"NoSuchSetting": "has no setting named NoSuchSetting", name: "holds a switch"} {
		if msg := suite.CallErr(t, "plugin_config_edit", map[string]any{"plugin": plugin, "set": map[string]any{set: "text"}}); !strings.Contains(msg, want) || !strings.Contains(msg, "nothing was changed") {
			t.Errorf("setting %s to text = %q, want %q", set, msg, want)
		}
	}
	if without != "" {
		if msg := suite.CallErr(t, "plugin_config", map[string]any{"plugin": without}); !strings.Contains(msg, "keeps no settings file with the server") {
			t.Errorf("%s, which keeps no settings with the server = %q", without, msg)
		}
	}
}

// embyPluginFiles is where the suite keeps the plugin files it hands Emby, and embyPluginHost where Emby's catalogue says to fetch them.
const (
	embyPluginFiles = "testdata/plugins/emby"
	embyPluginHost  = "embydata.com/admin/service/packageFiles/"
)

// serveEmbyPlugin has the suite's proxy hand Emby a plugin's real file, kept under testdata: the proxy keeps a stand-in for any program it
// downloads, and Emby checks a plugin's file against its catalogue. A recording run fetches a file not yet kept.
func serveEmbyPlugin(t *testing.T, file string) {
	t.Helper()

	kept := filepath.Join(embyPluginFiles, file)
	if _, err := os.Stat(kept); err != nil {
		if !testenv.Recording() {
			t.Fatalf("%s is not kept: record it with EMBYFIN_TEST_RECORD=1", kept)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+embyPluginHost+file, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("fetching %s: %v", file, err)
		}
		defer func() { _ = res.Body.Close() }()

		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("fetching %s: HTTP %d, %v", file, res.StatusCode, err)
		}
		if err := os.MkdirAll(embyPluginFiles, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(kept, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Cleanup(proxy.Serve(embyPluginHost+file, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, kept)
	})))
}

// On Emby a real plugin is installed from the catalogue, runs after a restart, is moved to a newer version and back, and is taken out again. An install
// whose file Emby refuses is an error that says why.
func TestEmbyPluginInstallAndUninstall(t *testing.T) {
	if isJellyfin() {
		t.Skip("TestPluginInstallAndUninstall does this on Jellyfin")
	}

	awaitCatalogue()

	// a small plugin of Emby's own that does nothing until it is given somewhere to send to
	const plugin, older, newest = "Discord", "1.2.2", "1.2.3"
	for _, v := range []string{older, newest} {
		serveEmbyPlugin(t, "Emby.Notifications.Discord.dll_"+v+".exe")
	}
	if p := installedPlugin(t, plugin); p != nil {
		t.Fatalf("%s is installed before the test: %v", plugin, p)
	}

	out := suite.Call(t, "plugin_install", map[string]any{"plugin": plugin, "version": older})
	if acctest.Str(out["installed"]) != plugin || acctest.Str(out["version"]) != older || !acctest.BoolOf(out["landed"]) || !acctest.BoolOf(out["pending_restart"]) || out["was"] != nil {
		t.Fatalf("plugin_install = %v", out)
	}
	if restarted := restartServer(t); !acctest.BoolOf(restarted["was_pending_restart"]) {
		t.Errorf("the restart after an install = %v", restarted)
	}
	if p := installedPlugin(t, plugin); p == nil || embyfin.CompareVersions(acctest.Str(p["version"]), older) != 0 {
		t.Fatalf("after the install and a restart %s is listed as %v", plugin, p)
	}

	// the catalogue now has a newer one of it, and installing with no version moves to that
	var offered bool
	for _, p := range acctest.Rows(t, suite.Call(t, "plugin_catalog", map[string]any{"only": "updates"})["plugins"], "plugins") {
		offered = offered || (acctest.Str(p["name"]) == plugin && acctest.Str(p["newest"]) == newest)
	}
	if !offered {
		t.Errorf("the catalogue's updates do not offer %s %s", plugin, newest)
	}
	moved := suite.Call(t, "plugin_install", map[string]any{"plugin": plugin})
	if acctest.Str(moved["version"]) != newest || embyfin.CompareVersions(acctest.Str(moved["was"]), older) != 0 || !acctest.BoolOf(moved["pending_restart"]) {
		t.Fatalf("plugin_install over an older version = %v", moved)
	}
	restartServer(t)
	if p := installedPlugin(t, plugin); p == nil || embyfin.CompareVersions(acctest.Str(p["version"]), newest) != 0 {
		t.Fatalf("after the move and a restart %s is listed as %v", plugin, p)
	}
	if msg := suite.CallErr(t, "plugin_install", map[string]any{"plugin": plugin}); !strings.Contains(msg, "is the version already installed") {
		t.Errorf("the same install again = %q", msg)
	}

	// and back down, which is how an update that went wrong is undone
	back := suite.Call(t, "plugin_install", map[string]any{"plugin": plugin, "version": older})
	if acctest.Str(back["version"]) != older || embyfin.CompareVersions(acctest.Str(back["was"]), newest) != 0 || back["removed"] != nil || !acctest.BoolOf(back["pending_restart"]) {
		t.Fatalf("plugin_install back to the older version = %v", back)
	}
	restartServer(t)
	if kept := versionsKept(t, plugin); len(kept) != 1 || embyfin.CompareVersions(acctest.Str(kept[0]["version"]), older) != 0 {
		t.Fatalf("after the move back and a restart %s is listed as %v", plugin, kept)
	}

	if msg := suite.CallErr(t, "plugin_uninstall", map[string]any{"plugin": plugin}); !strings.Contains(msg, "without confirm=true") || installedPlugin(t, plugin) == nil {
		t.Errorf("an uninstall without confirm = %q", msg)
	}
	gone := suite.Call(t, "plugin_uninstall", map[string]any{"plugin": plugin, "confirm": true})
	if acctest.Str(gone["uninstalled"]) != plugin || acctest.Str(gone["version"]) == "" || !acctest.BoolOf(gone["pending_restart"]) {
		t.Errorf("plugin_uninstall = %v", gone)
	}
	if restarted := restartServer(t); !acctest.BoolOf(restarted["was_pending_restart"]) {
		t.Errorf("the restart after an uninstall = %v", restarted)
	}
	if p := installedPlugin(t, plugin); p != nil {
		t.Errorf("after the uninstall and a restart %s is still listed: %v", plugin, p)
	}

	// a plugin whose file the suite does not keep comes down as the proxy's stand-in, which Emby refuses
	const unkept = "ACdb.tv"
	if msg := suite.CallErr(t, "plugin_install", map[string]any{"plugin": unkept}); !strings.Contains(msg, "then gave up on it") || !strings.Contains(msg, "Nothing was installed") {
		t.Errorf("an install whose download Emby refuses = %q", msg)
	}
	if installedPlugin(t, unkept) != nil {
		t.Errorf("%s is listed after an install Emby gave up on", unkept)
	}
	if msg := suite.CallErr(t, "plugin_set_state", map[string]any{"plugin": "Port Mapper", "enabled": false}); !strings.Contains(msg, "on Emby a plugin has no switch") {
		t.Errorf("plugin_set_state on Emby = %q", msg)
	}
}

// On Jellyfin a plugin is installed from the catalogue, runs after a restart, is moved to a newer version and back, is switched off and on, and
// is taken out again.
func TestPluginInstallAndUninstall(t *testing.T) {
	if !isJellyfin() {
		t.Skip("TestEmbyPluginInstallAndUninstall does this on Emby")
	}

	awaitCatalogue()

	var pick string
	for _, p := range acctest.Rows(t, suite.Call(t, "plugin_catalog", map[string]any{"only": "not_installed", "limit": 500})["plugins"], "plugins") {
		if acctest.Str(p["newest"]) != "" && !acctest.BoolOf(p["premium"]) {
			pick = acctest.Str(p["name"])

			break
		}
	}
	if pick == "" {
		t.Fatal("the catalogue offers nothing that is not installed")
	}
	if msg := suite.CallErr(t, "plugin_install", map[string]any{"plugin": pick, "version": "0.0.0.1"}); !strings.Contains(msg, "no version 0.0.0.1") {
		t.Errorf("a version the catalogue lacks = %q", msg)
	}

	// the version before the newest goes in first, to be moved up from
	one := acctest.Rows(t, suite.Call(t, "plugin_catalog", map[string]any{"plugin": pick})["plugins"], "plugins")
	if len(one) != 1 {
		t.Fatalf("plugin_catalog of %s alone lists %d plugins", pick, len(one))
	}
	versions := acctest.Rows(t, one[0]["versions"], "versions")
	if len(versions) < 2 {
		t.Fatalf("the catalogue has %d versions of %s, and the test moves between two", len(versions), pick)
	}
	older := acctest.Str(versions[1]["version"])

	first := suite.Call(t, "plugin_install", map[string]any{"plugin": pick, "version": older})
	if acctest.Str(first["installed"]) != pick || acctest.Str(first["version"]) != older || !acctest.BoolOf(first["landed"]) || !acctest.BoolOf(first["pending_restart"]) || first["was"] != nil {
		t.Fatalf("plugin_install = %v", first)
	}
	if restarted := restartServer(t); !acctest.BoolOf(restarted["was_pending_restart"]) {
		t.Errorf("the restart after an install = %v", restarted)
	}
	if p := installedPlugin(t, pick); p == nil || acctest.Str(p["version"]) != older || acctest.Str(p["status"]) != "Active" {
		t.Fatalf("after the install and a restart %s is listed as %v", pick, p)
	}

	out := suite.Call(t, "plugin_install", map[string]any{"plugin": pick})
	if acctest.Str(out["version"]) != acctest.Str(versions[0]["version"]) || acctest.Str(out["was"]) != older || !acctest.BoolOf(out["landed"]) || !acctest.BoolOf(out["pending_restart"]) {
		t.Fatalf("plugin_install over an older version = %v", out)
	}
	version := acctest.Str(out["version"])
	if msg := suite.CallErr(t, "plugin_install", map[string]any{"plugin": pick}); !strings.Contains(msg, "is the version already installed") {
		t.Errorf("the same install again = %q", msg)
	}
	restartServer(t)
	if p := installedPlugin(t, pick); p == nil || acctest.Str(p["version"]) != version || acctest.Str(p["status"]) != "Active" {
		t.Fatalf("after the move and a restart %s is listed as %v", pick, p)
	}

	// and back down: Jellyfin would keep the newer version and list it as broken, so the tool takes it out
	back := suite.Call(t, "plugin_install", map[string]any{"plugin": pick, "version": older})
	if removed := acctest.RowsOfAny(back["removed"]); acctest.Str(back["version"]) != older || acctest.Str(back["was"]) != version || len(removed) != 1 || acctest.Str(removed[0]) != version {
		t.Fatalf("plugin_install back to the older version = %v", back)
	}
	restartServer(t)
	if kept := versionsKept(t, pick); len(kept) != 1 || acctest.Str(kept[0]["version"]) != older || acctest.Str(kept[0]["status"]) != "Active" {
		t.Fatalf("after the move back and a restart %s is listed as %v", pick, kept)
	}
	version = older

	// a switch takes hold at the next start, and until then the server lists the plugin as waiting for one
	for _, c := range []struct {
		on           bool
		before, then string
	}{{false, "Active", "Disabled"}, {true, "Disabled", "Active"}} {
		switched := suite.Call(t, "plugin_set_state", map[string]any{"plugin": pick, "enabled": c.on})
		if acctest.Str(switched["before"]) != c.before || acctest.Str(switched["after"]) != "Restart" || !strings.Contains(acctest.Str(switched["note"]), "server_restart") {
			t.Errorf("plugin_set_state enabled=%v = %v", c.on, switched)
		}
		restartServer(t)
		if p := installedPlugin(t, pick); p == nil || acctest.Str(p["status"]) != c.then {
			t.Errorf("after enabled=%v and a restart %s is listed as %v, want %s", c.on, pick, p, c.then)
		}
	}

	if msg := suite.CallErr(t, "plugin_uninstall", map[string]any{"plugin": pick}); !strings.Contains(msg, "without confirm=true") || !strings.Contains(msg, "plugin_install could install it again") {
		t.Errorf("an uninstall without confirm = %q", msg)
	}
	gone := suite.Call(t, "plugin_uninstall", map[string]any{"plugin": pick, "confirm": true})
	if acctest.Str(gone["uninstalled"]) != pick || acctest.Str(gone["version"]) != version || !acctest.BoolOf(gone["pending_restart"]) {
		t.Errorf("plugin_uninstall = %v", gone)
	}
	restartServer(t)
	if p := installedPlugin(t, pick); p != nil {
		t.Errorf("after the uninstall and a restart %s is still listed: %v", pick, p)
	}
	if msg := suite.CallErr(t, "plugin_uninstall", map[string]any{"plugin": "TMDb", "confirm": true}); !strings.Contains(msg, "came with the server") {
		t.Errorf("taking out a plugin Jellyfin came with = %q", msg)
	}
}
