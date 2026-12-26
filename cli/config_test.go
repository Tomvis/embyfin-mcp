package cli

import (
	"bytes"
	"crypto/sha256"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/httpc"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// viper is global, so none of these can run in parallel and each resets it.
const (
	testServer = "http://nas:8096"
	testTool   = "item_get"
	testUse    = "embyfin-mcp"
	// the two backends, and a toolset, as flags and settings files name them
	testEmby     = "emby"
	testJellyfin = "jellyfin"
	testCuration = "curation"
)

// load drives the real flag wiring against a temporary home and working
// directory.
func load(t *testing.T, home, wd string) *FlagData {
	t.Helper()

	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("HOME", home)
	t.Chdir(wd)

	if err := configureFlags(&cobra.Command{Use: testUse}); err != nil {
		t.Fatalf("configureFlags: %v", err)
	}
	if err := loadConfig(); err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	return GetFlags()
}

// loadArgs is load with command-line arguments parsed as well.
func loadArgs(t *testing.T, home, wd string, args ...string) *FlagData {
	t.Helper()

	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("HOME", home)
	t.Chdir(wd)

	root := &cobra.Command{Use: testUse}
	if err := configureFlags(root); err != nil {
		t.Fatalf("configureFlags: %v", err)
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}
	if err := loadConfig(); err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	return GetFlags()
}

func write(t *testing.T, dir, body string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, ".embyfin-mcp"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// on is how a boolean is switched on from the environment.
const on = "true"

// A .embyfin-mcp in the working directory is documented as per-project
// settings, which it only is if it is found before the one in $HOME. viper
// reads the first file it finds.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestConfigFilePrecedence(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()

	t.Run("project wins over home", func(t *testing.T) {
		write(t, home, "SERVER=http://from-home\n")
		write(t, project, "SERVER=http://from-project\n")
		if got := load(t, home, project).Server; got != "http://from-project" {
			t.Errorf("server = %q, want the project config", got)
		}
	})

	t.Run("home is used when there is no project config", func(t *testing.T) {
		empty := t.TempDir()
		if got := load(t, home, empty).Server; got != "http://from-home" {
			t.Errorf("server = %q, want the home config", got)
		}
	})

	t.Run("no config at all is not an error", func(t *testing.T) {
		if got := load(t, t.TempDir(), t.TempDir()).Server; got != "" {
			t.Errorf("server = %q, want empty", got)
		}
	})
}

// The environment beats a config file, so a container can override what is
// baked into an image.
func TestEnvironmentOverridesConfigFile(t *testing.T) {
	home := t.TempDir()
	write(t, home, "SERVER=http://from-home\nTOKEN=from-home\n")

	t.Setenv("EMBYFIN_SERVER", "http://from-env")
	f := load(t, home, t.TempDir())

	if f.Server != "http://from-env" {
		t.Errorf("server = %q, want the environment", f.Server)
	}
	// and a key the environment did not set still comes from the file
	if f.Token != "from-home" {
		t.Errorf("token = %q, want the config file", f.Token)
	}
}

// A config file names a setting the way the environment does, less the
// prefix: TMDB_TOKEN for --tmdb-token. viper matched a file's keys against
// the flags' own spelling, so every two-word setting in a file was ignored
// without a word.
func TestConfigFileTwoWordKeys(t *testing.T) {
	home := t.TempDir()
	write(t, home, "SERVER=http://from-home\nTMDB_TOKEN=from-home\nREAD_ONLY=true\nDENY_TOOLS=item_delete\n")

	f := load(t, home, t.TempDir())
	if toolOptions(t, f).TMDBKey != "from-home" || !f.ReadOnly || len(f.DenyTools) != 1 || f.DenyTools[0] != "item_delete" {
		t.Errorf("tmdb token %q, read only %v, deny %v: want each from the file", f.TMDBToken, f.ReadOnly, f.DenyTools)
	}

	// and the environment still beats the file
	t.Setenv("EMBYFIN_TMDB_TOKEN", "from-env")
	if got := toolOptions(t, load(t, home, t.TempDir())).TMDBKey; got != "from-env" {
		t.Errorf("tmdb token = %q, want the environment", got)
	}
}

// TMDB calls its credential a read access token, so the setting is named for
// that; its older name still works, and the new one wins where both are set.
func TestTMDBTokenAndItsOlderName(t *testing.T) {
	home := t.TempDir()

	write(t, home, "TMDB_KEY=older\n")
	if got := toolOptions(t, load(t, home, t.TempDir())).TMDBKey; got != "older" {
		t.Errorf("TMDB_KEY alone = %q", got)
	}
	write(t, home, "TMDB_KEY=older\nTMDB_TOKEN=newer\n")
	if got := toolOptions(t, load(t, home, t.TempDir())).TMDBKey; got != "newer" {
		t.Errorf("both = %q, want the token", got)
	}

	// the two names are one setting: a flag or the environment under either
	// name beats the file under the other, as it would under the same name
	write(t, home, "TMDB_TOKEN=from-file\n")
	t.Setenv("EMBYFIN_TMDB_KEY", "from-env-key")
	if got := toolOptions(t, load(t, home, t.TempDir())).TMDBKey; got != "from-env-key" {
		t.Errorf("file TMDB_TOKEN and env TMDB_KEY = %q, want the environment", got)
	}
	if got := toolOptions(t, loadArgs(t, home, t.TempDir(), "--tmdb-key", "from-flag")).TMDBKey; got != "from-flag" {
		t.Errorf("file TMDB_TOKEN, env TMDB_KEY and --tmdb-key = %q, want the flag", got)
	}
	if got := toolOptions(t, loadArgs(t, home, t.TempDir(), "--tmdb-token", "from-token-flag", "--tmdb-key", "from-key-flag")).TMDBKey; got != "from-token-flag" {
		t.Errorf("both flags = %q, want --tmdb-token", got)
	}
}

// Every documented EMBYFIN_* variable has to actually reach its field; a
// typo in the binding map is invisible until someone sets the variable and
// nothing happens.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestEnvironmentBindings(t *testing.T) {
	dir := t.TempDir()
	for _, env := range []struct {
		key, value string
		check      func(*FlagData) bool
	}{
		{"EMBYFIN_BACKEND", "jellyfin", func(f *FlagData) bool { return f.Backend == "jellyfin" }},
		{"EMBYFIN_SERVER", testServer, func(f *FlagData) bool { return f.Server == testServer }},
		{"EMBYFIN_TOKEN", "tok", func(f *FlagData) bool { return f.Token == "tok" }},
		{"EMBYFIN_CERTIFICATE_FINGERPRINT", "AB:CD", func(f *FlagData) bool { return f.CertificateFingerprint == "AB:CD" }},
		{"EMBYFIN_READ_ONLY", on, func(f *FlagData) bool { return f.ReadOnly }},
		{"EMBYFIN_ENABLE_WRITE", on, func(f *FlagData) bool { return f.EnableWrite }},
		{"EMBYFIN_ENABLE_DELETE", on, func(f *FlagData) bool { return f.EnableDelete }},
		{"EMBYFIN_LISTEN", ":8080", func(f *FlagData) bool { return f.Listen == ":8080" }},
		{"EMBYFIN_AUTH_TOKEN", "bearer", func(f *FlagData) bool { return f.AuthToken == "bearer" }},
		{"EMBYFIN_ALLOW_NO_AUTH", on, func(f *FlagData) bool { return f.AllowNoAuth }},
		{"EMBYFIN_ALLOW_HTTP", on, func(f *FlagData) bool { return f.AllowHTTP }},
		{"EMBYFIN_TMDB_TOKEN", "token", func(f *FlagData) bool { return f.TMDBToken == "token" }},
		{"EMBYFIN_TMDB_KEY", "key", func(f *FlagData) bool { return f.TMDBKey == "key" }},
		{"EMBYFIN_ANIME_LIST", "/lists/anime.xml", func(f *FlagData) bool { return f.AnimeList == "/lists/anime.xml" }},
		{"EMBYFIN_TOOLSETS", "curation", func(f *FlagData) bool { return len(f.Toolsets) == 1 && f.Toolsets[0] == "curation" }},
		{"EMBYFIN_ALLOW_TOOLS", testTool, func(f *FlagData) bool { return len(f.AllowTools) == 1 && f.AllowTools[0] == testTool }},
		{"EMBYFIN_DENY_TOOLS", "*_delete", func(f *FlagData) bool { return len(f.DenyTools) == 1 && f.DenyTools[0] == "*_delete" }},
	} {
		t.Setenv(env.key, env.value)
		if f := load(t, dir, dir); !env.check(f) {
			t.Errorf("%s=%s did not reach its field: %+v", env.key, env.value, f)
		}
		_ = os.Unsetenv(env.key)
	}
}

// NewClient is where a missing server, token or a bad backend is caught,
// before anything tries to talk to the media server.
func TestNewClientValidation(t *testing.T) {
	t.Parallel()

	if _, err := (&FlagData{Backend: testEmby}).NewClient(); err == nil {
		t.Error("a client with no server should be refused")
	}
	if _, err := (&FlagData{Backend: testEmby, Server: testServer}).NewClient(); err == nil {
		t.Error("a client with no token should be refused")
	}
	if _, err := (&FlagData{Backend: "plex", Server: testServer, Token: "t"}).NewClient(); err == nil {
		t.Error("an unknown backend should be refused")
	}
	if _, err := (&FlagData{Backend: "Jellyfin", Server: "https://nas:8920", Token: "t"}).NewClient(); err != nil {
		t.Errorf("a complete configuration was refused: %v", err)
	}

	// a server on plain http across the network is refused with the switch that allows it, and taken with that switch
	if _, err := (&FlagData{Backend: testEmby, Server: testServer, Token: "t"}).NewClient(); err == nil || !strings.Contains(err.Error(), "--allow-http / EMBYFIN_ALLOW_HTTP") {
		t.Errorf("a server on plain http = %v, want a refusal that names --allow-http", err)
	}
	if _, err := (&FlagData{Backend: testEmby, Server: testServer, Token: "t", AllowHTTP: true}).NewClient(); err != nil {
		t.Errorf("a server on plain http with --allow-http was refused: %v", err)
	}
	if _, err := (&FlagData{Backend: testEmby, Server: "http://localhost:8096", Token: "t"}).NewClient(); err != nil {
		t.Errorf("a server on this machine over plain http was refused: %v", err)
	}
}

// --config names the settings file to read, and it is read in place of the
// usual ones: nothing of a .embyfin-mcp in the working directory or in $HOME
// reaches an instance told to read another, which is how two instances serve
// two servers. The environment can name it too, a flag beats that, and a
// leading ~/ is the home directory.
func TestConfigFlagReadsThatFileAndNoOther(t *testing.T) {
	home, wd := t.TempDir(), t.TempDir()
	write(t, home, "SERVER=http://from-home\nTOKEN=home-token\nENABLE_DELETE=true\nTMDB_TOKEN=home-tmdb\n")
	write(t, wd, "TOOLSETS=curation\n")
	second := filepath.Join(home, ".embyfin-mcp-jf")
	if err := os.WriteFile(second, []byte("BACKEND=jellyfin\nSERVER=http://second\nTOKEN=second-token\nREAD_ONLY=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	third := filepath.Join(wd, "third.env")
	if err := os.WriteFile(third, []byte("SERVER=http://third\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// with no file named, the usual ones are read as before: the first
	// found, which is the working directory's
	if f := load(t, home, wd); !slices.Equal(f.Toolsets, []string{testCuration}) || f.Server != "" {
		t.Errorf("with no file named: %+v", f)
	}

	for name, f := range map[string]*FlagData{
		"the flag":            loadArgs(t, home, wd, "--config", second),
		"the flag, from home": loadArgs(t, home, wd, "--config", "~/.embyfin-mcp-jf"),
	} {
		if f.Backend != testJellyfin || f.Server != "http://second" || f.Token != "second-token" || !f.ReadOnly {
			t.Errorf("%s: the named file was not read: %+v", name, f)
		}
		if f.EnableDelete || f.TMDBToken != "" || len(f.Toolsets) != 0 {
			t.Errorf("%s: settings of a file that was not named came through: delete %v, tmdb %q, toolsets %v", name, f.EnableDelete, f.TMDBToken, f.Toolsets)
		}
	}

	t.Setenv(configEnv, second)
	if f := load(t, home, wd); f.Server != "http://second" || f.EnableDelete {
		t.Errorf("named by the environment: %+v", f)
	}
	if f := loadArgs(t, home, wd, "--config", third); f.Server != "http://third" || f.Backend != testEmby {
		t.Errorf("a flag over the environment's file: %+v", f)
	}
	// and a flag or the environment still beats what the file says
	t.Setenv("EMBYFIN_SERVER", "http://from-env")
	if f := loadArgs(t, home, wd, "--config", second, "--backend", testEmby); f.Server != "http://from-env" || f.Backend != testEmby || f.Token != "second-token" {
		t.Errorf("a flag and the environment over the named file: %+v", f)
	}
}

// A settings file that was named and is not there is an error, not a run
// with no settings: an instance meant for one server would otherwise come
// up with nothing, or be given another's by the environment.
func TestConfigFlagNamingNoFileIsAnError(t *testing.T) {
	home := t.TempDir()
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("HOME", home)
	t.Chdir(home)

	root := &cobra.Command{Use: testUse}
	if err := configureFlags(root); err != nil {
		t.Fatal(err)
	}
	if err := root.ParseFlags([]string{"--config", filepath.Join(home, "no-such-file")}); err != nil {
		t.Fatal(err)
	}
	if err := loadConfig(); err == nil || !strings.Contains(err.Error(), "reading the settings file") || !strings.Contains(err.Error(), "no-such-file") {
		t.Errorf("a named file that is not there = %v", err)
	}
}

// A server on https with a certificate of its own is reached when that certificate's fingerprint is given, and refused when another is, or
// none, or one that does not read.
func TestNewClientTrustsACertificateByItsFingerprint(t *testing.T) {
	t.Parallel()

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ServerName":"nas","Version":"4.10.0.40","Id":"abc"}`))
	}))
	// the handshakes refused below are the point, not news
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	own, other := sha256.Sum256(srv.Certificate().Raw), sha256.Sum256([]byte("another certificate"))

	for _, c := range []struct {
		name, fingerprint string
		reached           bool
	}{
		{"its own", httpc.Fingerprint(own[:]), true},
		{"another", httpc.Fingerprint(other[:]), false},
		{"no", "", false},
	} {
		ec, err := (&FlagData{Backend: testEmby, Server: srv.URL, Token: "t", CertificateFingerprint: c.fingerprint}).NewClient()
		if err != nil {
			t.Fatalf("%s fingerprint: %v", c.name, err)
		}

		info, err := ec.SystemInfo(t.Context())
		if reached := err == nil && info.Version == "4.10.0.40"; reached != c.reached {
			t.Errorf("with %s fingerprint, reached = %v (%v)", c.name, reached, err)
		}
	}

	if _, err := (&FlagData{Backend: testEmby, Server: srv.URL, Token: "t", CertificateFingerprint: "not one"}).NewClient(); err == nil {
		t.Error("a fingerprint that does not read was taken")
	}
}

// A line of the settings file that cannot be read is not repeated, in the log or in the error: it may hold a key.
func TestABadConfigLineIsNotRepeated(t *testing.T) {
	const key = "Q_CFNjTuj7aj-not-a-real-token"

	var logged bytes.Buffer
	was := clog.Log.Out
	clog.Log.SetOutput(&logged)
	t.Cleanup(func() { clog.Log.SetOutput(was) })

	home := t.TempDir()
	write(t, home, "SERVER="+testServer+"\ntmdb-token="+key+"\n")
	load(t, home, t.TempDir())

	if said := logged.String(); !strings.Contains(said, filepath.Join(home, ".embyfin-mcp")) || !strings.Contains(said, "each line is NAME=value") || strings.Contains(said, key) {
		t.Errorf("logged %q", said)
	}

	// and a file that was named answers the same way
	viper.Reset()
	t.Setenv(configEnv, filepath.Join(home, ".embyfin-mcp"))
	if err := configureFlags(&cobra.Command{Use: testUse}); err != nil {
		t.Fatalf("configureFlags: %v", err)
	}
	if err := loadConfig(); err == nil || !strings.Contains(err.Error(), "each line is NAME=value") || strings.Contains(err.Error(), key) {
		t.Errorf("loadConfig of a named file with a bad line = %v", err)
	}
}
