package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	coreTool = "item_get"
	cmdTools = "tools"
)

// isolate keeps a developer's own settings out of a run: with a real server configured in ~/.embyfin-mcp or the environment, info would connect to
// it.
func isolate(t *testing.T, home string) {
	t.Helper()

	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())

	// a variable set to nothing is one not set
	f := configureFlags(&cobra.Command{Use: toolName})
	f.flags.VisitAll(func(flag *pflag.Flag) { t.Setenv(f.from.EnvName(flag.Name), "") })
}

// run executes the command tree the binary builds, beside an empty home folder, and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	return runAt(t, t.TempDir(), args...)
}

// runAt is run beside a home folder of the test's own, for one with a settings file in it.
func runAt(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()

	isolate(t, home)

	root := Make()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()

	return out.String(), err
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestMakeBuildsTheCommands(t *testing.T) {
	out, err := run(t, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{"serve", "info", "version", cmdTools} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from --help:\n%s", want, out)
		}
	}

	out, err = run(t)
	if err != nil || !strings.Contains(out, "embyfin-mcp help") {
		t.Errorf("bare invocation = %q, %v", out, err)
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestVersionCommand(t *testing.T) {
	out, err := run(t, "version")
	if err != nil || !strings.HasPrefix(out, "embyfin-mcp ") {
		t.Errorf("version = %q, %v", out, err)
	}
}

// A command that talks to the server refuses to start without a server and token, before any connection is attempted.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoNeedsConnectionParams(t *testing.T) {
	_, err := run(t, "info")
	if err == nil || !strings.Contains(err.Error(), "server") {
		t.Errorf("info with nothing configured = %v, want a complaint about server", err)
	}
	_, err = run(t, "serve", "--server", "http://nas:8096")
	if err == nil || !strings.Contains(err.Error(), "token") {
		t.Errorf("serve with no token = %v, want a complaint about token", err)
	}
}

// `embyfin-mcp tools` needs no server, so it has to work with nothing configured - which is also what makes it the one command a test can drive end
// to end.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommand(t *testing.T) {
	out, err := run(t, cmdTools)
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// the default is core, so those are listed and nothing else is
	for _, want := range []string{"core", "server_info", "library_items", coreTool} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from `tools`:\n%s", want, out)
		}
	}
	if strings.Contains(out, "audit_duplicates") {
		t.Error("an audit tool is listed by default; the default is core")
	}
	// and it says how to get more
	for _, want := range []string{"toolsets:", "families:", "--toolsets all", "only tools that read are listed", "--enable-write", flagEnableDelete} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from the footer:\n%s", want, out)
		}
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandToolsets(t *testing.T) {
	out, err := run(t, cmdTools, "--toolsets", "curation", "-q")
	if err != nil {
		t.Fatalf("tools --toolsets curation: %v", err)
	}
	lines := strings.Fields(out)
	if len(lines) < 20 {
		t.Errorf("curation listed %d tools, want the whole set", len(lines))
	}
	if !strings.Contains(out, "audit_duplicates") {
		t.Error("audit_duplicates missing from curation")
	}
	if !strings.Contains(out, coreTool) {
		t.Error("core was not included alongside curation")
	}

	// -q prints names only, so nothing should carry a description
	if strings.Contains(out, "read ") || strings.Contains(out, "Find ") {
		t.Errorf("-q printed more than names:\n%s", out)
	}

	out, err = run(t, cmdTools, "--toolsets", "all", "--enable-write", flagEnableDelete)
	if err != nil {
		t.Fatalf("tools --toolsets all: %v", err)
	}
	if !strings.Contains(out, "item_delete") || strings.Contains(out, "delete tools are hidden") {
		t.Errorf("--enable-delete did not list the delete tools:\n%s", out)
	}

	// --ask lists the same tools, the writes marked as asking, and the delete tools still need their own flag
	out, err = run(t, cmdTools, "--toolsets", "all", "--enable-write", "--ask", "--enable-delete=false")
	if err != nil {
		t.Fatalf("tools --ask: %v", err)
	}
	for _, want := range []string{"write, asks", "ask first: each call waits for the person at the client to say yes", "delete tools are hidden"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from `tools --ask`:\n%s", want, out)
		}
	}
	if strings.Contains(out, "item_delete") {
		t.Errorf("--ask by itself listed a delete tool:\n%s", out)
	}

	out, err = run(t, cmdTools, "--toolsets", "all", "--enable-write", "--ask", flagEnableDelete)
	if err != nil || !strings.Contains(out, "delete, asks") {
		t.Errorf("tools --ask --enable-delete = %v:\n%s", err, out)
	}

	// with nothing loaded that changes there is nothing to ask about, and a delete is a change
	for _, flag := range []string{"--ask", flagEnableDelete} {
		if _, err = run(t, cmdTools, flag, "--enable-write=false"); err == nil || !strings.Contains(err.Error(), flag+" needs --enable-write") {
			t.Errorf("tools %s = %v, want it refused", flag, err)
		}
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandRejectsAnUnknownToolset(t *testing.T) {
	_, err := run(t, cmdTools, "--toolsets", "nope")
	if err == nil {
		t.Fatal("an unknown toolset should fail the command")
	}
	if !strings.Contains(err.Error(), "curation") {
		t.Errorf("the error should name the valid sets: %v", err)
	}
}

// A plain http choice that contradicts itself stops the start before anything is asked of the server.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestAPlainHTTPChoiceThatContradictsItself(t *testing.T) {
	if _, err := run(t, "info", "--server", "http://nas.invalid:8096", "--token", "t", "--allow-http", "--allow-http-for", "nas.invalid:8096"); err == nil || !strings.Contains(err.Error(), "narrows nothing") {
		t.Errorf("info with --allow-http and --allow-http-for = %v, want one of them asked for", err)
	}

	if _, err := run(t, "info", "--server", "https://nas.invalid:8920", "--token", "t", "--allow-http-for", "https://nas.invalid:8920"); err == nil || !strings.Contains(err.Error(), "--allow-http-for (EMBYFIN_ALLOW_HTTP_FOR) lists an address that is not plain http") {
		t.Errorf("info with an https address in --allow-http-for = %v, want it refused by name", err)
	}
}

// Every command that reads a setting reads the settings file, and stops on one that is wrong. One that reads none still runs beside it.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestCommandsReadTheSettingsFile(t *testing.T) {
	home := t.TempDir()
	write(t, home, ".embyfin-mcp", "TOOLSETS=watching\n")
	out, err := runAt(t, home, cmdTools, "-q")
	if listed := strings.Fields(out); err != nil || !slices.Contains(listed, "user_next_up") || slices.Contains(listed, "audit_duplicates") {
		t.Errorf("tools beside a file naming the watching set listed %v, %v", listed, err)
	}

	// a file in the folder the tool is started in is not read: isolate starts it in an empty one, so write one there
	isolate(t, t.TempDir())
	write(t, ".", ".embyfin-mcp", "TOOLSETS=watching\n")
	root := Make()
	var here bytes.Buffer
	root.SetOut(&here)
	root.SetArgs([]string{cmdTools, "-q"})
	if err := root.Execute(); err != nil || slices.Contains(strings.Fields(here.String()), "user_next_up") {
		t.Errorf("a settings file in the folder started in was read: %v\n%s", err, here.String())
	}

	wrong := t.TempDir()
	path := write(t, wrong, ".embyfin-mcp", "SERVER="+testServer+"\nTOKEN="+testKey+"\nREAD_ONLY=true\n")
	for _, args := range [][]string{{cmdTools}, {"info"}, {"serve"}} {
		if _, err := runAt(t, wrong, args...); err == nil || !strings.Contains(err.Error(), "READ_ONLY in "+path+" names no setting") || strings.Contains(err.Error(), testKey) {
			t.Errorf("%v beside a file with a name that is no setting = %v, want the start stopped", args, err)
		}
	}

	// how much is logged is a setting too, and a word that is no level stops the start
	noLevel := t.TempDir()
	write(t, noLevel, ".embyfin-mcp", "LOG=loud\n")
	if _, err := runAt(t, noLevel, cmdTools); err == nil || !strings.Contains(err.Error(), "is not a value --log takes") {
		t.Errorf("tools beside a file with a log level that is none = %v, want the start stopped", err)
	}

	if out, err := runAt(t, wrong, "version"); err != nil || !strings.HasPrefix(out, "embyfin-mcp ") {
		t.Errorf("version beside a wrong settings file = %q, %v", out, err)
	}
}
