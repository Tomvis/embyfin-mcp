package cli

import (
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

	"github.com/katbyte/embyfin-mcp/tools"
	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/go-kt/settings"
	"github.com/spf13/cobra"
)

const (
	testServer = "http://nas:8096"
	testTool   = "item_get"
	// the two backends, and a toolset, as flags and settings files name them
	testEmby     = "emby"
	testJellyfin = "jellyfin"
	testCuration = "curation"
	testWatching = "watching"
	testAll      = "all"
	// where a value came from, as the value
	fromEnv  = "from-env"
	fromFile = "from-file"
	// a pattern for tools
	testDeletes = "*_delete"
	// a flag more than one test passes
	flagEnableDelete = "--enable-delete"
	// a key no error may repeat
	testKey = "Q_CFNjTuj7aj-not-a-real-token"
)

// load reads a command line as the binary does and fills the rest of the settings from the environment given and the settings file in home. Reading
// the settings is go-kt's and tested there; what is tested here is that every setting of this tool is read that way.
func load(t *testing.T, home string, env map[string]string, args ...string) (*FlagData, error) {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	f.from.Home = home
	f.from.Getenv = func(name string) (string, bool) {
		value, set := env[name]

		return value, set
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}

	err := f.load(root)

	return f, err
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// A flag beats the environment, and the environment the settings file, for this tool's own settings and the ones every server shares.
func TestSettingsComeFromFlagsTheEnvironmentAndTheHomeFile(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	write(t, home, ".embyfin-mcp", "BACKEND=jellyfin\nSERVER=https://from-file\nTOKEN=from-file\ncertificate-fingerprint=AB:CD\nEMBYFIN_TMDB_TOKEN=from-file\nANIME_LIST=/lists/anime.xml\nENABLE_WRITE=true\nALLOW_HTTP_FOR=http://nas:8096, other:8096\nTOOLSETS=curation, watching\nLISTEN=:1\nAUTH_TOKEN=from-file\n")

	f, err := load(t, home, map[string]string{"EMBYFIN_SERVER": "https://from-env", "EMBYFIN_TOKEN": fromEnv, "EMBYFIN_ALLOW_HTTP": "true", "EMBYFIN_AUTH_TOKEN": fromEnv, "EMBYFIN_ENABLE_DELETE": "true", "EMBYFIN_DENY_TOOLS": testDeletes}, "--server", testServer, "--allow-tools", testTool)
	if err != nil {
		t.Fatal(err)
	}

	if f.Backend != testJellyfin || f.Server != testServer || f.Token != fromEnv || f.CertificateFingerprint != "AB:CD" || !f.Plain.Allow || f.TMDBToken != fromFile || f.AnimeList != "/lists/anime.xml" {
		t.Errorf("this tool's settings: backend %q, server %q, fingerprint %q, plain http %t, anime list %q, and the key and token from %q and %q", f.Backend, f.Server, f.CertificateFingerprint, f.Plain.Allow, f.AnimeList, f.Token, f.TMDBToken)
	}
	if len(f.Plain.For) != 2 || f.Plain.For[0] != testServer || f.Plain.For[1] != "other:8096" {
		t.Errorf("the servers plain http is allowed for = %q, want the two the file lists", f.Plain.For)
	}

	if !f.Tools.EnableWrite || !f.Tools.EnableDelete || f.Tools.Ask || !slices.Equal(f.Tools.Toolsets, []string{testCuration, testWatching}) || !slices.Equal(f.Tools.Allow, []string{testTool}) || !slices.Equal(f.Tools.Deny, []string{testDeletes}) {
		t.Errorf("which tools = %+v", f.Tools)
	}

	if f.Serve.Listen != ":1" || f.Serve.AuthToken != fromEnv || f.Serve.AllowNoAuth || f.Serve.Name != toolName || f.Serve.EnvPrefix != "EMBYFIN" {
		t.Errorf("how it serves: listen %q, no auth %t, name %q, prefix %q, token from %q", f.Serve.Listen, f.Serve.AllowNoAuth, f.Serve.Name, f.Serve.EnvPrefix, f.Serve.AuthToken)
	}
}

// With no settings file and nothing in the environment, nothing is set but the backend: the tool only reads, over stdio.
func TestNothingIsSetByDefault(t *testing.T) {
	t.Parallel()

	f, err := load(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}

	if f.Backend != testEmby || f.Server != "" || f.Token != "" || f.Plain.Allow || len(f.Plain.For) != 0 || f.TMDBToken != "" || f.Tools.EnableWrite || f.Tools.EnableDelete || f.Tools.Ask || f.Serve.Listen != "" || f.Serve.AllowNoAuth {
		t.Errorf("flags = %+v, want nothing set", f)
	}
}

// --config names a settings file to read in place of the one in home, which is how two instances serve two servers, and a name in either that is no
// setting stops the start. --read-only and the TMDB token's older name were settings once: a file that still holds one is told so, and not quietly
// left to do nothing.
func TestTheSettingsFile(t *testing.T) {
	t.Parallel()

	home, elsewhere := t.TempDir(), t.TempDir()
	write(t, home, ".embyfin-mcp", "SERVER=https://from-home\nTOKEN=from-home\nENABLE_WRITE=true\n")
	named := write(t, elsewhere, "second", "BACKEND=jellyfin\nSERVER=https://from-named\n")

	for name, how := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"the flag":     {nil, []string{"--config", named}},
		"the variable": {map[string]string{"EMBYFIN_CONFIG": named}, nil},
	} {
		if f, err := load(t, home, how.env, how.args...); err != nil || f.Backend != testJellyfin || f.Server != "https://from-named" || f.Token != "" || f.Tools.EnableWrite {
			t.Errorf("a file named by %s: backend %q, server %q, token set %t, writes %t, %v; want the named file alone", name, f.Backend, f.Server, f.Token != "", f.Tools.EnableWrite, err)
		}
	}

	if _, err := load(t, home, nil, "--config", filepath.Join(elsewhere, "no-such-file")); err == nil || !strings.Contains(err.Error(), "no-such-file") {
		t.Errorf("a named file that is not there = %v, want the start stopped", err)
	}

	for name, body := range map[string]string{"READ_ONLY": "SERVER=" + testServer + "\nREAD_ONLY=true\n", "TMDB_KEY": "TMDB_KEY=" + testKey + "\n", "ENABLE_WRITES": "ENABLE_WRITES=true\nTOKEN=" + testKey + "\n"} {
		wrong := t.TempDir()
		path := write(t, wrong, ".embyfin-mcp", body)
		if _, err := load(t, wrong, nil); err == nil || !strings.Contains(err.Error(), name+" in "+path+" names no setting") || strings.Contains(err.Error(), testKey) {
			t.Errorf("a file holding %s: %v, want the start stopped naming it and the file", name, err)
		}
	}
}

// The binary registers core unless told otherwise, with nothing that changes anything, and what cannot be meant is refused in this tool's own names.
func TestToolOptions(t *testing.T) {
	t.Parallel()

	options := func(args ...string) (tools.Options, error) {
		f, err := load(t, t.TempDir(), nil, args...)
		if err != nil {
			t.Fatalf("load with %v: %v", args, err)
		}

		return f.ToolOptions()
	}

	opts, err := options()
	if err != nil || !slices.Equal(opts.Toolsets, DefaultToolsets) || opts.EnableWrite || opts.EnableDelete || opts.Ask || len(opts.Allow) != 0 || opts.TMDBToken != "" {
		t.Errorf("with nothing asked for = %+v, %v", opts, err)
	}

	opts, err = options("--toolsets", testWatching+","+testAll, "--allow-tools", "library_*", "--deny-tools", testDeletes, "--enable-write", flagEnableDelete, "--ask", "--tmdb-token", "k", "--anime-list", "/lists/anime.xml")
	if err != nil || !slices.Equal(opts.Toolsets, []string{testWatching, testAll}) || !slices.Equal(opts.Allow, []string{"library_*"}) || !slices.Equal(opts.Deny, []string{testDeletes}) || !opts.EnableWrite || !opts.EnableDelete || !opts.Ask || opts.TMDBToken != "k" || opts.AnimeList != "/lists/anime.xml" {
		t.Errorf("everything asked for = %+v, %v", opts, err)
	}

	// deletes and asking are changes, so each is refused with writes off, naming this tool's variable
	for _, alone := range []string{flagEnableDelete, "--ask"} {
		if _, err := options(alone); err == nil || !strings.Contains(err.Error(), alone+" needs --enable-write (EMBYFIN_ENABLE_WRITE=true)") {
			t.Errorf("%s with writes off = %v", alone, err)
		}
	}
}

// NewClient is where a missing server, token or a bad backend is caught, before anything tries to talk to the media server.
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

	// a server on plain http across the network is refused with the two settings that allow it, and taken with either
	plain := func(allow settings.PlainHTTP) *FlagData {
		return &FlagData{Backend: testEmby, Server: testServer, Token: "t", Plain: allow, from: settings.From{Prefix: envPrefix}}
	}
	if _, err := plain(settings.PlainHTTP{}).NewClient(); err == nil || !strings.Contains(err.Error(), "--allow-http-for nas:8096 (EMBYFIN_ALLOW_HTTP_FOR) allows this server alone, or --allow-http (EMBYFIN_ALLOW_HTTP=true) any") {
		t.Errorf("a server on plain http = %v, want a refusal that names both settings", err)
	}
	if _, err := plain(settings.PlainHTTP{Allow: true}).NewClient(); err != nil {
		t.Errorf("a server on plain http with --allow-http was refused: %v", err)
	}

	// --allow-http-for takes the servers it names, by url or by host and port, and still refuses any other
	for _, named := range []string{testServer, strings.TrimPrefix(testServer, "http://"), testServer + "/emby"} {
		if _, err := plain(settings.PlainHTTP{For: []string{"http://other:8096", named}}).NewClient(); err != nil {
			t.Errorf("a server on plain http with --allow-http-for %s was refused: %v", named, err)
		}
	}
	if _, err := plain(settings.PlainHTTP{For: []string{"http://other:8096"}}).NewClient(); err == nil || !strings.Contains(err.Error(), "--allow-http-for nas:8096") {
		t.Errorf("a server --allow-http-for does not name = %v, want a refusal that says how to name it", err)
	}
	if _, err := (&FlagData{Backend: testEmby, Server: "http://localhost:8096", Token: "t"}).NewClient(); err != nil {
		t.Errorf("a server on this machine over plain http was refused: %v", err)
	}
}

// A server on https with a certificate of its own is reached when that certificate's fingerprint is given, and refused when another is, or none, or
// one that does not read.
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
