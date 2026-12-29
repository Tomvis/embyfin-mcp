package tools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// pluginServer is a server with plugins installed, a catalogue of more, settings for some, and a restart that takes a while.
type pluginServer struct {
	*fakeServer

	mu sync.Mutex
	// plugins are what is installed, and settings each one's settings document by id, as the server sends it
	plugins  []map[string]any
	settings map[string]string
	// pending is the server saying a change waits for a restart, and landsAfter how many reads of its info an install takes to show
	pending    bool
	landsAfter int
	// cannotRestart is a server that can only stop; awayFor is how many times it does not answer whether it is up after a restart, -1 for it never
	// going away
	cannotRestart bool
	awayFor       int
	away          int
	playing       int
	running       bool
	// installs, uninstalls, switches, restarts and posted are what the server was asked to do
	installs []string
	// failsWith is why the server gives up on the next install, which only its log says; log is that log
	failsWith  string
	log        string
	uninstalls []string
	switches   []string
	restarts   int
	// shutdowns counts the asks to stop, and staysUp is a server that takes one and goes on answering
	shutdowns int
	staysUp   bool
	posted    map[string][]string
}

// packageCatalogue is what the fake's catalogue offers, in Emby's words: a plugin installed and out of date, one installed and current, one not
// installed whose newest version needs a newer server and whose next is a beta, and three that are not plugins for a server at all.
const packageCatalogue = `[
  {"name":"Zzyzx Subtitles","guid":"aaaaaaaa-0000-0000-0000-000000000001","type":"UserInstalled","targetSystem":"Server","category":"Subtitles","shortDescription":"Fetches subtitles","owner":"quux","versions":[
    {"versionStr":"1.9.0","classification":"Release","requiredVersionStr":"4.8.0.0","timestamp":"2026-01-01T00:00:00.0000000Z"},
    {"versionStr":"1.10.0.0","classification":"Release","requiredVersionStr":"4.8.0.0","timestamp":"2026-03-01T00:00:00.0000000Z","description":"Fixes"}]},
  {"name":"Plugh Metadata","guid":"aaaaaaaa-0000-0000-0000-000000000002","type":"UserInstalled","targetSystem":"Server","category":"Metadata","shortDescription":"Fetches metadata","isPremium":true,"versions":[
    {"versionStr":"2.0.0.0","classification":"Release","requiredVersionStr":"4.8.0.0"}]},
  {"name":"Xyzzy Reports","guid":"aaaaaaaa-0000-0000-0000-000000000003","type":"UserInstalled","targetSystem":"Server","category":"Reporting","shortDescription":"Counts things","versions":[
    {"versionStr":"3.2.0.0","classification":"Release","requiredVersionStr":"4.12.0.0"},
    {"versionStr":"3.1.5.0","classification":"Beta","requiredVersionStr":"4.8.0.0"},
    {"versionStr":"3.1.0.0","classification":"Release","requiredVersionStr":"4.8.0.0"}]},
  {"name":"MBServer","guid":"aaaaaaaa-0000-0000-0000-000000000004","type":"System","targetSystem":"Server","versions":[{"versionStr":"4.10.0.40","classification":"Release"}]},
  {"name":"Withdrawn","guid":"aaaaaaaa-0000-0000-0000-000000000005","type":"Hidden","targetSystem":"Server","versions":[{"versionStr":"1.0.0.0","classification":"Release"}]},
  {"name":"A Theme","guid":"aaaaaaaa-0000-0000-0000-000000000006","type":"UserInstalled","targetSystem":"MBClassic","versions":[{"versionStr":"1.0.0.0","classification":"Release"}]}
]`

// jellyfinCatalogue is the same first plugin in Jellyfin's words, which offers only what the server can run.
const jellyfinCatalogue = `[
  {"name":"Zzyzx Subtitles","guid":"aaaaaaaa-0000-0000-0000-000000000001","category":"Subtitles","description":"Fetches subtitles","owner":"quux","versions":[
    {"version":"1.9.0.0","targetAbi":"12.0.0.0","repositoryName":"Stable","repositoryUrl":"https://repo.invalid/manifest.json"},
    {"version":"1.10.0.0","targetAbi":"12.0.0.0","repositoryName":"Stable","repositoryUrl":"https://repo.invalid/manifest.json"}]}
]`

// pluginSettingsDoc is a plugin's settings with a credential, an address that carries one, a number too long for a float and a group.
//
//nolint:gosec // made-up credentials, there to be hidden
const pluginSettingsDoc = `{"Enabled":true,"Languages":["en","fr"],"MaxResults":9007199254740993,"ApiKey":"sekrit","Pin":"1234","Hook":"https://quux:hunter2@example.invalid/hook?token=abc","Empty":null,"Group":{"Depth":2,"ClientSecret":"shh"}}`

func newPluginServer(t *testing.T) *pluginServer {
	t.Helper()

	s := &pluginServer{fakeServer: newFakeServer(t), awayFor: 3, posted: map[string][]string{}, settings: map[string]string{"aaaaaaaa-0000-0000-0000-000000000001": pluginSettingsDoc}, plugins: []map[string]any{
		{"Name": "Zzyzx Subtitles", "Version": "1.9.0.0", "Id": "aaaaaaaa-0000-0000-0000-000000000001", "ConfigurationFileName": "zzyzx.xml", "CanUninstall": true, "Status": "Active"},
		{"Name": "Plugh Metadata", "Version": "2.0.0.0", "Id": "aaaaaaaa-0000-0000-0000-000000000002", "CanUninstall": false, "Status": "Active"},
		{"Name": "Hand Made", "Version": "0.1.0.0", "Id": "aaaaaaaa-0000-0000-0000-000000000009", "CanUninstall": true, "Status": "Active"},
	}}

	s.mux.HandleFunc("GET /System/Info/Public", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.away > 0 {
			s.away--
			http.Error(w, "starting", http.StatusServiceUnavailable)

			return
		}
		writeJSON(t, w, map[string]any{"ServerName": "zz", "Version": "4.10.0.40", "Id": "s1"})
	})
	s.mux.HandleFunc("GET /System/Info", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.landsAfter > 0 {
			s.landsAfter--
			if s.landsAfter == 0 {
				s.pending = true
			}
		}
		writeJSON(t, w, map[string]any{"ServerName": "zz", "Version": "4.10.0.40", "Id": "s1", "HasPendingRestart": s.pending, "CanSelfRestart": !s.cannotRestart})
	})
	s.mux.HandleFunc("GET /Plugins", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		writeJSON(t, w, s.plugins)
	})
	s.mux.HandleFunc("GET /Packages", func(w http.ResponseWriter, _ *http.Request) {
		if s.jellyfin {
			writeRaw(t, w, jellyfinCatalogue)

			return
		}
		writeRaw(t, w, packageCatalogue)
	})
	s.mux.HandleFunc("POST /Packages/Installed/{name}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.installs = append(s.installs, r.PathValue("name")+"?"+r.URL.RawQuery)
		// Jellyfin keeps the version it had beside the new one, set aside
		if s.jellyfin {
			for _, p := range s.plugins {
				if p["Id"] == r.URL.Query().Get("assemblyGuid") {
					p["Status"] = "Superseded"
				}
			}
			s.plugins = append(s.plugins, map[string]any{"Name": r.PathValue("name"), "Version": r.URL.Query().Get("version"), "Id": r.URL.Query().Get("assemblyGuid"), "CanUninstall": true, "Status": "Restart"})
			s.pending = true
		}
		if s.failsWith != "" {
			//nolint:dupword // Emby names the kind of error twice
			s.log += fmt.Sprintf("2026-01-05 08:00:%02d.000 Error InstallationManager: Package installation failed\n\t*** Error Report ***\n\tSystem.Exception: System.Exception: %s\n\t   at Emby.Server.Implementations.Updates.InstallationManager.PerformPackageInstallation()\n", len(s.installs), s.failsWith)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("GET /System/Logs/Query", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, page(map[string]any{"Name": "embyserver.txt", "Size": 9, "DateCreated": "2026-01-05T00:00:01Z", "DateModified": "2026-01-05T08:34:54Z"}))
	})
	s.mux.HandleFunc("GET /System/Logs/{name}", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		_, _ = io.WriteString(w, s.log)
	})
	s.mux.HandleFunc("GET /Plugins/{id}/Configuration", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		doc, ok := s.settings[r.PathValue("id")]
		if !ok {
			http.Error(w, "Object reference not set to an instance of an object.", http.StatusInternalServerError)

			return
		}
		writeRaw(t, w, doc)
	})
	s.mux.HandleFunc("POST /Plugins/{id}/Configuration", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		defer s.mu.Unlock()

		id := r.PathValue("id")
		s.posted[id], s.settings[id] = append(s.posted[id], string(raw)), string(raw)
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("POST /Plugins/{id}/{version}/{switch}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.switches = append(s.switches, r.PathValue("id")+" "+r.PathValue("version")+" "+r.PathValue("switch"))
		for _, p := range s.plugins {
			if p["Id"] == r.PathValue("id") {
				p["Status"] = map[string]string{"Disable": "Disabled", "Enable": "Restart"}[r.PathValue("switch")]
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	uninstall := func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.uninstalls = append(s.uninstalls, strings.TrimPrefix(r.URL.Path, "/Plugins/"))
		s.pending = true
		w.WriteHeader(http.StatusNoContent)
	}
	s.mux.HandleFunc("DELETE /Plugins/{id}", uninstall)
	s.mux.HandleFunc("DELETE /Plugins/{id}/{version}", uninstall)
	s.mux.HandleFunc("POST /System/Shutdown", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.shutdowns++
		if !s.staysUp {
			s.away = 1 << 30
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("POST /System/Restart", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.restarts++
		if s.awayFor >= 0 {
			s.away, s.pending = s.awayFor, false
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("GET /Sessions", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		sessions := make([]map[string]any, 0, 1+s.playing)
		sessions = append(sessions, map[string]any{"Id": "idle", "DeviceName": "Idle"})
		for range s.playing {
			sessions = append(sessions, map[string]any{"Id": "p", "DeviceName": "TV", "NowPlayingItem": map[string]any{"Id": "1", "Name": "Zzyzx"}})
		}
		writeJSON(t, w, sessions)
	})
	s.mux.HandleFunc("GET /ScheduledTasks", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		state := "Idle"
		if s.running {
			state = "Running"
		}
		writeJSON(t, w, []map[string]any{{"Id": "t1", "Key": "RefreshLibrary", "Name": "Scan media library", "State": state}})
	})

	return s
}

// tools is a session on the plugin tools with a wait short enough for a test, deletes on or off.
func (s *pluginServer) tools(t *testing.T, opts Options) *mcp.ClientSession {
	t.Helper()

	r := &registry{client: s.client(t), opts: opts, settle: time.Millisecond}
	registerPluginTools(r)

	return hostRegistry(t, r)
}

// The catalogue is the plugins for a server, each with the version installed and the newest finished one this server can run; the server itself, a
// withdrawn plugin and one for another program are left out, and an installed plugin the catalogue lacks is named.
func TestPluginCatalog(t *testing.T) {
	t.Parallel()

	cs := newPluginServer(t).tools(t, Options{})
	out := mustCall(t, cs, "plugin_catalog", map[string]any{})
	rows := objects(t, out["plugins"], "plugins")
	if number(t, out["total"], "total") != 3 || len(rows) != 3 || out["server_version"] != "4.10.0.40" || !slices.Equal(texts(out["not_offered"]), []string{"Hand Made"}) {
		t.Fatalf("plugin_catalog = %v", out)
	}
	if p := rows[0]; p["name"] != "Plugh Metadata" || p["installed"] != "2.0.0.0" || p["newest"] != "2.0.0.0" || p["update"] != nil || !boolean(t, p["premium"], "premium") {
		t.Errorf("an installed plugin that is current = %v", p)
	}
	// 3.2 needs a newer server and 3.1.5 is a beta, so 3.1 is the newest it would install
	if p := rows[1]; p["name"] != "Xyzzy Reports" || p["installed"] != nil || p["newest"] != "3.1.0.0" || p["versions"] != nil {
		t.Errorf("a plugin whose newest versions this server cannot take = %v", p)
	}
	// 1.10 is after 1.9, which reading the numbers as text gets backwards
	if p := rows[2]; p["name"] != "Zzyzx Subtitles" || p["installed"] != "1.9.0.0" || p["newest"] != "1.10.0.0" || !boolean(t, p["update"], "update") || p["released"] == nil {
		t.Errorf("an installed plugin that is out of date = %v", p)
	}

	out = mustCall(t, cs, "plugin_catalog", map[string]any{"only": "updates"})
	if rows = objects(t, out["plugins"], "plugins"); len(rows) != 1 || rows[0]["name"] != "Zzyzx Subtitles" || number(t, out["matched"], "matched") != 1 {
		t.Errorf("only=updates = %v", out)
	}
	out = mustCall(t, cs, "plugin_catalog", map[string]any{"only": "not_installed", "search": "COUNTS"})
	if rows = objects(t, out["plugins"], "plugins"); len(rows) != 1 || rows[0]["name"] != "Xyzzy Reports" {
		t.Errorf("only=not_installed with a search = %v", out)
	}

	// one plugin by name is answered with its versions, newest first
	out = mustCall(t, cs, "plugin_catalog", map[string]any{"plugin": "xyzzy reports"})
	rows = objects(t, out["plugins"], "plugins")
	if len(rows) != 1 {
		t.Fatalf("plugin=xyzzy reports = %v", out)
	}
	versions := objects(t, rows[0]["versions"], "versions")
	if len(versions) != 3 || versions[0]["version"] != "3.2.0.0" || versions[0]["needs"] != "4.12.0.0" || versions[1]["class"] != "Beta" || versions[2]["version"] != "3.1.0.0" {
		t.Errorf("the versions of one plugin = %v", versions)
	}

	out = mustCall(t, cs, "plugin_catalog", map[string]any{"limit": 1})
	if rows = objects(t, out["plugins"], "plugins"); len(rows) != 1 || !strings.Contains(text(out["note"]), "1 of 3 shown") {
		t.Errorf("limit=1 = %v", out)
	}
	if msg := mustRefuse(t, cs, "plugin_catalog", map[string]any{"only": "new"}); !strings.Contains(msg, "installed, updates or not_installed") {
		t.Errorf("only=new refused with %q", msg)
	}
	if msg := mustRefuse(t, cs, "plugin_catalog", map[string]any{"plugin": "MBServer"}); !strings.Contains(msg, `no plugin named "MBServer"`) {
		t.Errorf("the server itself asked for as a plugin = %q", msg)
	}
}

// A plugin is installed only with deletes on, from the catalogue alone, at the newest version this server can run unless another is named, and the
// answer says whether the server was seen to have it.
func TestPluginInstall(t *testing.T) {
	t.Parallel()

	s := newPluginServer(t)
	if msg := mustRefuse(t, session(t, s.fakeServer, Options{EnableWrite: true}), "plugin_install", map[string]any{"plugin": "Xyzzy Reports"}); !strings.Contains(msg, "without --enable-delete") || !strings.Contains(msg, "Nothing was installed") {
		t.Errorf("an install with deletes off = %q", msg)
	}
	// under --ask too, and before anyone is asked
	asking, person := askingSession(t, s.fakeServer, Options{EnableWrite: true, Ask: true}, "accept")
	if msg := mustRefuse(t, asking, "plugin_install", map[string]any{"plugin": "Xyzzy Reports"}); !strings.Contains(msg, "without --enable-delete") || len(person.seen()) != 0 {
		t.Errorf("an install with deletes off under --ask = %q, after asking %q", msg, person.seen())
	}

	cs := s.tools(t, Options{EnableWrite: true, EnableDelete: true})
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"plugin": "Hand Made"}, `no plugin named "Hand Made"`},
		{map[string]any{"plugin": "MBServer"}, `no plugin named "MBServer"`},
		{map[string]any{"plugin": "Xyzzy Reports", "version": "9.9"}, "no version 9.9 of Xyzzy Reports"},
		{map[string]any{"plugin": "Plugh Metadata"}, "Plugh Metadata 2.0.0.0 is the version already installed"},
		{map[string]any{"plugin": "Zzyzx Subtitles", "version": "1.9.0"}, "Zzyzx Subtitles 1.9.0.0 is the version already installed"},
	} {
		if msg := mustRefuse(t, cs, "plugin_install", c.args); !strings.Contains(msg, c.want) || !strings.Contains(msg, "Nothing was installed") && !strings.Contains(msg, "catalogue has no plugin") {
			t.Errorf("%v refused with %q, want %q", c.args, msg, c.want)
		}
	}
	if len(s.installs) != 0 {
		t.Fatalf("a refused install was sent: %v", s.installs)
	}

	// an update: the newest it can run, what was there before, and the server seen to want a restart
	s.landsAfter = 3
	out := mustCall(t, cs, "plugin_install", map[string]any{"plugin": "zzyzx subtitles"})
	if out["installed"] != "Zzyzx Subtitles" || out["version"] != "1.10.0.0" || out["was"] != "1.9.0.0" || !boolean(t, out["landed"], "landed") || !boolean(t, out["pending_restart"], "pending_restart") || !strings.Contains(text(out["note"]), "server_restart") {
		t.Errorf("an update = %v", out)
	}
	if want := "Zzyzx Subtitles?AssemblyGuid=aaaaaaaa-0000-0000-0000-000000000001&UpdateClass=Release&Version=1.10.0.0"; len(s.installs) != 1 || s.installs[0] != want {
		t.Errorf("the server was asked for %v, want %s", s.installs, want)
	}

	// a beta by name, on a server that already wanted a restart and so shows no sign of this one
	out = mustCall(t, cs, "plugin_install", map[string]any{"plugin": "aaaaaaaa000000000000000000000003", "version": "3.1.5.0"})
	if out["installed"] != "Xyzzy Reports" || out["class"] != "Beta" || out["was"] != nil || boolean(t, out["landed"], "landed") || !strings.Contains(text(out["note"]), "was not seen to finish") {
		t.Errorf("a beta installed by name = %v", out)
	}
	if len(s.installs) != 2 || !strings.HasSuffix(s.installs[1], "UpdateClass=Beta&Version=3.1.5.0") {
		t.Errorf("the server was asked for %v", s.installs)
	}

	// an install the server takes and then gives up on, which only its log says: once, and not again for an install that follows it
	s.mu.Lock()
	s.failsWith = "Download validation failed for Xyzzy Reports.  Probably corrupted during transfer."
	s.mu.Unlock()
	if msg := mustRefuse(t, cs, "plugin_install", map[string]any{"plugin": "Xyzzy Reports"}); !strings.Contains(msg, "then gave up on it: Download validation failed for Xyzzy Reports.") || !strings.Contains(msg, "Nothing was installed") {
		t.Errorf("an install the server gave up on = %q", msg)
	}
	s.mu.Lock()
	s.failsWith = ""
	s.mu.Unlock()
	if out := mustCall(t, cs, "plugin_install", map[string]any{"plugin": "Xyzzy Reports"}); boolean(t, out["landed"], "landed") || !strings.Contains(text(out["note"]), "was not seen to finish") {
		t.Errorf("an install after one that failed = %v", out)
	}
}

// A plugin's settings are given with its credentials hidden, and changed one setting at a time: only a setting it has, to a value of the kind it
// holds, with every other setting sent back as it came.
func TestPluginSettings(t *testing.T) {
	t.Parallel()

	s := newPluginServer(t)
	cs := s.tools(t, Options{})
	out := mustCall(t, cs, "plugin_config", map[string]any{"plugin": "zzyzx subtitles"})
	settings := object(t, out["settings"], "settings")
	if settings["ApiKey"] != "(hidden)" || settings["Pin"] != "(hidden)" || object(t, settings["Group"], "Group")["ClientSecret"] != "(hidden)" || !boolean(t, settings["Enabled"], "Enabled") || settings["Empty"] != nil {
		t.Errorf("settings = %v", settings)
	}
	if !slices.Equal(texts(out["hidden"]), []string{"ApiKey", "Group.ClientSecret", "Pin"}) {
		t.Errorf("hidden = %v", out["hidden"])
	}
	if raw := string(mustJSON(t, out)); strings.Contains(raw, "sekrit") || strings.Contains(raw, "hunter2") || strings.Contains(raw, "abc") || strings.Contains(raw, "1234") || strings.Contains(raw, "shh") {
		t.Errorf("a credential is given: %s", raw)
	}
	if msg := mustRefuse(t, cs, "plugin_config", map[string]any{"plugin": "Plugh Metadata"}); !strings.Contains(msg, "keeps no settings file with the server") {
		t.Errorf("a plugin with no settings file = %q", msg)
	}
	if msg := mustRefuse(t, cs, "plugin_config", map[string]any{"plugin": "Nope"}); !strings.Contains(msg, `no plugin named "Nope" is installed`) || !strings.Contains(msg, "Zzyzx Subtitles") {
		t.Errorf("a plugin that is not installed = %q", msg)
	}

	for _, c := range []struct {
		set  map[string]any
		want string
	}{
		{map[string]any{}, "name at least one setting"},
		{map[string]any{"Enabld": false}, "has no setting named Enabld"},
		{map[string]any{"Enabled": "no"}, "Enabled holds a switch (true or false) and was given text"},
		{map[string]any{"Languages": "en"}, "Languages holds a list and was given text"},
		{map[string]any{"Group": 1}, "Group holds a group of settings and was given a number"},
	} {
		if msg := mustRefuse(t, cs, "plugin_config_edit", map[string]any{"plugin": "Zzyzx Subtitles", "set": c.set}); !strings.Contains(msg, c.want) {
			t.Errorf("set %v refused with %q, want %q", c.set, msg, c.want)
		}
	}
	// the same values again are nothing to send
	out = mustCall(t, cs, "plugin_config_edit", map[string]any{"plugin": "Zzyzx Subtitles", "set": map[string]any{"Enabled": true, "Group.Depth": 2}})
	if len(objects(t, out["changed"], "changed")) != 0 || !slices.Equal(texts(out["unchanged"]), []string{"Enabled", "Group.Depth"}) {
		t.Errorf("an edit that changes nothing = %v", out)
	}
	id := "aaaaaaaa-0000-0000-0000-000000000001"
	if len(s.posted[id]) != 0 {
		t.Fatalf("a refused or empty edit was sent: %v", s.posted[id])
	}

	out = mustCall(t, cs, "plugin_config_edit", map[string]any{"plugin": "Zzyzx Subtitles", "set": map[string]any{"Enabled": false, "Languages": []any{"de"}, "Group.Depth": 5, "ApiKey": "new", "Empty": "now set"}})
	changed := objects(t, out["changed"], "changed")
	if len(changed) != 5 || changed[0]["setting"] != "ApiKey" || changed[0]["before"] != "(hidden)" || changed[0]["after"] != "(hidden)" || changed[2]["setting"] != "Enabled" || !boolean(t, changed[2]["before"], "before") || boolean(t, changed[2]["after"], "after") {
		t.Errorf("changed = %v", changed)
	}
	if len(s.posted[id]) != 1 {
		t.Fatalf("the settings were sent %d times", len(s.posted[id]))
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(s.posted[id][0]), &sent); err != nil {
		t.Fatal(err)
	}
	// what was not named goes back as it came: the long number, the pin, the address with its sign-in
	if raw := s.posted[id][0]; !strings.Contains(raw, "9007199254740993") || sent["Pin"] != "1234" || !strings.Contains(raw, "quux:hunter2@example.invalid/hook?token=abc") || sent["ApiKey"] != "new" || object(t, sent["Group"], "Group")["ClientSecret"] != "shh" {
		t.Errorf("the settings sent back = %s", raw)
	}
}

// Jellyfin switches a plugin off and on by its version, and Emby has no such switch.
func TestPluginSetState(t *testing.T) {
	t.Parallel()

	emby := newPluginServer(t)
	if msg := mustRefuse(t, emby.tools(t, Options{}), "plugin_set_state", map[string]any{"plugin": "Zzyzx Subtitles", "enabled": false}); !strings.Contains(msg, "on Emby a plugin has no switch") || len(emby.switches) != 0 {
		t.Errorf("a switch on Emby = %q, sending %v", msg, emby.switches)
	}

	jf := newPluginServer(t)
	jf.jellyfin = true
	cs := jf.tools(t, Options{})
	if msg := mustRefuse(t, cs, "plugin_set_state", map[string]any{"plugin": "Zzyzx Subtitles"}); !strings.Contains(msg, "enabled") {
		t.Errorf("a switch with neither way named = %q", msg)
	}
	out := mustCall(t, cs, "plugin_set_state", map[string]any{"plugin": "Zzyzx Subtitles", "enabled": false})
	if out["before"] != "Active" || out["after"] != "Disabled" || out["version"] != "1.9.0.0" {
		t.Errorf("switched off = %v", out)
	}
	out = mustCall(t, cs, "plugin_set_state", map[string]any{"plugin": "Zzyzx Subtitles", "enabled": true})
	if out["before"] != "Disabled" || out["after"] != "Restart" {
		t.Errorf("switched on = %v", out)
	}
	if want := []string{"aaaaaaaa-0000-0000-0000-000000000001 1.9.0.0 Disable", "aaaaaaaa-0000-0000-0000-000000000001 1.9.0.0 Enable"}; !slices.Equal(jf.switches, want) {
		t.Errorf("the server was asked %v, want %v", jf.switches, want)
	}
}

// A plugin is taken out only on a confirm, after saying whether the catalogue could put it back, and one that came with the server is not.
func TestPluginUninstall(t *testing.T) {
	t.Parallel()

	s := newPluginServer(t)
	cs := s.tools(t, Options{EnableWrite: true, EnableDelete: true})
	if msg := mustRefuse(t, cs, "plugin_uninstall", map[string]any{"plugin": "Zzyzx Subtitles"}); !strings.Contains(msg, "refusing to uninstall Zzyzx Subtitles 1.9.0.0 without confirm=true") || !strings.Contains(msg, "the server's catalogue offers it") {
		t.Errorf("an uninstall without confirm = %q", msg)
	}
	if msg := mustRefuse(t, cs, "plugin_uninstall", map[string]any{"plugin": "Hand Made"}); !strings.Contains(msg, "does not offer it, so it could not be installed again from here") {
		t.Errorf("an uninstall of a plugin the catalogue lacks, without confirm = %q", msg)
	}
	if len(s.uninstalls) != 0 {
		t.Fatalf("a refused uninstall was sent: %v", s.uninstalls)
	}

	out := mustCall(t, cs, "plugin_uninstall", map[string]any{"plugin": "Hand Made", "confirm": true})
	if out["uninstalled"] != "Hand Made" || out["version"] != "0.1.0.0" || !boolean(t, out["pending_restart"], "pending_restart") || !strings.Contains(text(out["offered"]), "does not offer it") {
		t.Errorf("an uninstall = %v", out)
	}
	if !slices.Equal(s.uninstalls, []string{"aaaaaaaa-0000-0000-0000-000000000009"}) {
		t.Errorf("the server was asked to take out %v", s.uninstalls)
	}

	// Jellyfin takes one out by its version, and refuses one that came with it
	jf := newPluginServer(t)
	jf.jellyfin = true
	cs = jf.tools(t, Options{EnableWrite: true, EnableDelete: true})
	if msg := mustRefuse(t, cs, "plugin_uninstall", map[string]any{"plugin": "Plugh Metadata", "confirm": true}); !strings.Contains(msg, "came with the server") {
		t.Errorf("an uninstall of a plugin that came with the server = %q", msg)
	}
	mustCall(t, cs, "plugin_uninstall", map[string]any{"plugin": "Zzyzx Subtitles", "confirm": true})
	if !slices.Equal(jf.uninstalls, []string{"aaaaaaaa-0000-0000-0000-000000000001/1.9.0.0"}) {
		t.Errorf("Jellyfin was asked to take out %v", jf.uninstalls)
	}
}

// Jellyfin lists a plugin once for each version it keeps. The one it runs is the plugin, a move down takes the newer version out, and an uninstall
// takes them all.
func TestPluginVersionsJellyfinKeeps(t *testing.T) {
	t.Parallel()

	const id = "aaaaaaaa-0000-0000-0000-000000000001"

	// moved up and not yet restarted: the old version is listed first, set aside
	s := newPluginServer(t)
	s.jellyfin = true
	s.plugins = append(s.plugins, map[string]any{"Name": "Zzyzx Subtitles", "Version": "1.10.0.0", "Id": id, "CanUninstall": true, "Status": "Restart"})
	s.plugins[0]["Status"] = "Superseded"
	cs := s.tools(t, Options{EnableWrite: true, EnableDelete: true})

	if rows := objects(t, mustCall(t, cs, "plugin_catalog", map[string]any{"plugin": "Zzyzx Subtitles"})["plugins"], "plugins"); len(rows) != 1 || rows[0]["installed"] != "1.10.0.0" || rows[0]["update"] != nil {
		t.Errorf("the catalogue's row for a plugin kept at two versions = %v", rows)
	}
	if msg := mustRefuse(t, cs, "plugin_install", map[string]any{"plugin": "Zzyzx Subtitles"}); !strings.Contains(msg, "1.10.0.0 is the version already installed") || len(s.installs) != 0 {
		t.Errorf("an install of the version waiting for a restart = %q, sending %v", msg, s.installs)
	}
	if out := mustCall(t, cs, "plugin_uninstall", map[string]any{"plugin": "Zzyzx Subtitles", "confirm": true}); out["version"] != "1.10.0.0" {
		t.Errorf("an uninstall of a plugin kept at two versions = %v", out)
	}
	if want := []string{id + "/1.9.0.0", id + "/1.10.0.0"}; !slices.Equal(s.uninstalls, want) {
		t.Errorf("Jellyfin was asked to take out %v, want %v", s.uninstalls, want)
	}

	// a version that would not load is not the plugin while another runs, though it is the newer
	broken := newPluginServer(t)
	broken.jellyfin = true
	broken.plugins = append(broken.plugins, map[string]any{"Name": "Zzyzx Subtitles", "Version": "1.10.0.0", "Id": id, "CanUninstall": true, "Status": "Malfunctioned"})
	if out := mustCall(t, broken.tools(t, Options{}), "plugin_set_state", map[string]any{"plugin": "Zzyzx Subtitles", "enabled": false}); out["version"] != "1.9.0.0" {
		t.Errorf("a switch of a plugin whose newer version is broken = %v", out)
	}

	// a move down: the newer version, which Jellyfin would keep and fail to load, is taken out once the older has landed
	down := newPluginServer(t)
	down.jellyfin = true
	down.plugins[0]["Version"] = "1.10.0.0"
	out := mustCall(t, down.tools(t, Options{EnableWrite: true, EnableDelete: true}), "plugin_install", map[string]any{"plugin": "Zzyzx Subtitles", "version": "1.9.0.0"})
	if out["version"] != "1.9.0.0" || out["was"] != "1.10.0.0" || fmt.Sprint(out["removed"]) != "[1.10.0.0]" || !boolean(t, out["landed"], "landed") {
		t.Errorf("a move down = %v", out)
	}
	if want := []string{id + "/1.10.0.0"}; !slices.Equal(down.uninstalls, want) {
		t.Errorf("after a move down Jellyfin was asked to take out %v, want %v", down.uninstalls, want)
	}

	// a move up leaves the older one to the server, which drops it as it starts
	up := newPluginServer(t)
	up.jellyfin = true
	out = mustCall(t, up.tools(t, Options{EnableWrite: true, EnableDelete: true}), "plugin_install", map[string]any{"plugin": "Zzyzx Subtitles"})
	if out["version"] != "1.10.0.0" || out["was"] != "1.9.0.0" || out["removed"] != nil || len(up.uninstalls) != 0 {
		t.Errorf("a move up = %v, taking out %v", out, up.uninstalls)
	}
}

// A shutdown is refused without confirm and while the server is busy, and otherwise watches for the server to stop answering.
func TestServerShutdown(t *testing.T) {
	t.Parallel()

	s := newPluginServer(t)
	cs := s.tools(t, Options{EnableWrite: true, EnableDelete: true})

	if msg := mustRefuse(t, cs, "server_shutdown", map[string]any{}); !strings.Contains(msg, "without confirm=true") || !strings.Contains(msg, "Nobody is watching now. No task is running.") {
		t.Errorf("a shutdown without confirm = %q", msg)
	}
	s.playing, s.running = 2, true
	if msg := mustRefuse(t, cs, "server_shutdown", map[string]any{"confirm": true}); !strings.Contains(msg, "refusing to shut down the server while it is busy: 2 playing") || !strings.Contains(msg, "running: Scan media library") || !strings.Contains(msg, "even_if_busy shuts it down anyway") {
		t.Errorf("a shutdown of a busy server = %q", msg)
	}
	if msg := mustRefuse(t, cs, "server_shutdown", map[string]any{"even_if_busy": true}); !strings.Contains(msg, "2 are watching now and are cut off. It ends Scan media library.") {
		t.Errorf("a shutdown of a busy server without confirm = %q", msg)
	}
	if s.shutdowns != 0 {
		t.Fatalf("a refused shutdown was sent %d times", s.shutdowns)
	}

	// a server that takes the ask and goes on answering is not said to have stopped
	s.staysUp = true
	if out := mustCall(t, cs, "server_shutdown", map[string]any{"confirm": true, "even_if_busy": true}); boolean(t, out["stopped"], "stopped") || !strings.Contains(text(out["note"]), "still answering") || s.shutdowns != 1 {
		t.Errorf("a shutdown the server took and did not do = %v", out)
	}

	s.staysUp = false
	out := mustCall(t, cs, "server_shutdown", map[string]any{"confirm": true, "even_if_busy": true})
	if !boolean(t, out["stopped"], "stopped") || number(t, out["was_playing"], "was_playing") != 2 || len(texts(out["was_running"])) != 1 || s.shutdowns != 2 {
		t.Errorf("server_shutdown = %v", out)
	}
}

// A restart is refused while the server is busy or cannot start itself again, and otherwise waits for the server to go away and come back.
func TestServerRestart(t *testing.T) {
	t.Parallel()

	s := newPluginServer(t)
	cs := s.tools(t, Options{})

	s.cannotRestart = true
	if msg := mustRefuse(t, cs, "server_restart", map[string]any{}); !strings.Contains(msg, "cannot restart itself") {
		t.Errorf("a restart of a server that can only stop = %q", msg)
	}
	s.cannotRestart, s.playing, s.running = false, 2, true
	if msg := mustRefuse(t, cs, "server_restart", map[string]any{}); !strings.Contains(msg, "2 playing") || !strings.Contains(msg, "running: Scan media library") || !strings.Contains(msg, "even_if_busy") {
		t.Errorf("a restart of a busy server = %q", msg)
	}
	if s.restarts != 0 {
		t.Fatalf("a refused restart was sent %d times", s.restarts)
	}

	s.pending = true
	out := mustCall(t, cs, "server_restart", map[string]any{"even_if_busy": true})
	if !boolean(t, out["restarted"], "restarted") || !boolean(t, out["was_pending_restart"], "was_pending_restart") || boolean(t, out["pending_restart"], "pending_restart") || number(t, out["was_playing"], "was_playing") != 2 || !slices.Equal(texts(out["was_running"]), []string{"Scan media library"}) || out["server_version"] != "4.10.0.40" {
		t.Errorf("a restart = %v", out)
	}
	if s.restarts != 1 {
		t.Errorf("the server was asked to restart %d times", s.restarts)
	}

	// a server that takes the ask and never goes away is said to have done that, not to have restarted
	s.playing, s.running, s.awayFor = 0, false, -1
	out = mustCall(t, cs, "server_restart", map[string]any{})
	if boolean(t, out["restarted"], "restarted") || !strings.Contains(text(out["note"]), "was not seen to go away and come back") {
		t.Errorf("a restart that never showed = %v", out)
	}
}

// The question a person is asked about each plugin tool says what that call puts at stake.
func TestThePluginToolsAsk(t *testing.T) {
	t.Parallel()

	s := newPluginServer(t)
	cs, a := askingSession(t, s.fakeServer, Options{EnableWrite: true, Ask: true, EnableDelete: true}, "decline")
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"plugin_install", map[string]any{"plugin": "Xyzzy Reports"}, "It runs code from outside inside the server."},
		{"plugin_uninstall", map[string]any{"plugin": "Hand Made", "confirm": true}, "The plugin stops at the server's next start."},
		{"plugin_config_edit", map[string]any{"plugin": "Zzyzx Subtitles", "set": map[string]any{"ApiKey": "new", "Enabled": false}}, "It can change or remove what is there."},
		{"server_restart", map[string]any{}, "Nobody is watching now. No task is running."},
	} {
		mustRefuse(t, cs, c.tool, c.args)

		q := a.seen()
		if asked := q[len(q)-1]; !strings.Contains(asked, c.want) || strings.Contains(asked, "new") && c.tool == "plugin_config_edit" {
			t.Errorf("%s %v asked %q, want it to say %q", c.tool, c.args, asked, c.want)
		}
	}
	// a call that only says what would go is not asked about, and a read never is
	mustRefuse(t, cs, "plugin_uninstall", map[string]any{"plugin": "Hand Made"})
	mustCall(t, cs, "plugin_catalog", map[string]any{})
	if q := a.seen(); len(q) != 4 {
		t.Errorf("the person was asked %d times: %q", len(q), q)
	}

	// a restart of a busy server is refused before anyone is asked, and one told to go on says how many are watching
	s.playing, s.running = 2, true
	if msg := mustRefuse(t, cs, "server_restart", map[string]any{}); !strings.Contains(msg, "2 playing") || len(a.seen()) != 4 {
		t.Errorf("a restart of a busy server = %q, after %d questions", msg, len(a.seen()))
	}
	mustRefuse(t, cs, "server_restart", map[string]any{"even_if_busy": true})
	if q := a.seen(); len(q) != 5 || !strings.Contains(q[len(q)-1], "2 are watching now and are cut off. It ends Scan media library.") {
		t.Errorf("a restart of a busy server asked %q", q)
	}
	s.playing, s.running = 1, false
	mustRefuse(t, cs, "server_restart", map[string]any{"even_if_busy": true})
	if q := a.seen(); !strings.Contains(q[len(q)-1], "1 is watching now and is cut off. No task is running.") {
		t.Errorf("a restart with one watching asked %q", q[len(q)-1])
	}
	s.cannotRestart = true
	if msg := mustRefuse(t, cs, "server_restart", map[string]any{}); !strings.Contains(msg, "cannot restart itself") || len(a.seen()) != 6 {
		t.Errorf("a restart of a server that can only stop = %q, after %d questions", msg, len(a.seen()))
	}

	for _, q := range a.seen() {
		t.Log(q)
	}
	if len(s.installs)+len(s.uninstalls)+s.restarts+len(s.posted) != 0 {
		t.Errorf("a declined call reached the server: %v %v %d %v", s.installs, s.uninstalls, s.restarts, s.posted)
	}
}
