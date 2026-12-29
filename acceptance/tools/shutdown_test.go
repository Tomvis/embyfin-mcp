//go:build acceptance

package tools_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// The server is shut down through the tool: not without confirm, and with it the server stops answering. It is then started again where it runs, as
// the tool says someone must, and is back with what it had.
func TestTheServerIsShutDown(t *testing.T) {
	container := os.Getenv("EMBYFIN_TEST_CONTAINER")
	if container == "" {
		t.Skip("EMBYFIN_TEST_CONTAINER is not set, so the server could not be started again")
	}
	version := acctest.Str(suite.Call(t, "server_info", nil)["version"])
	libraries := len(acctest.Rows(t, suite.Call(t, "library_list", nil)["libraries"], "libraries"))

	if msg := suite.CallErr(t, "server_shutdown", map[string]any{"even_if_busy": true}); !strings.Contains(msg, "without confirm=true") || !strings.Contains(msg, "nothing here can start again") {
		t.Errorf("server_shutdown without confirm = %q", msg)
	}
	if _, err := suite.Invoke("server_info", nil); err != nil {
		t.Fatalf("the server does not answer after a refused shutdown: %v", err)
	}

	// whatever happens below, the server the rest of the suite needs is started again, the test's own context having ended by then
	ctx, started := context.WithoutCancel(t.Context()), false
	start := func() {
		if started {
			return
		}
		started = true
		if out, err := exec.CommandContext(ctx, "docker", "start", container).CombinedOutput(); err != nil { //nolint:gosec // the suite's own container, named by what started it
			t.Fatalf("docker start %s: %v: %s", container, err, out)
		}
		if !acctest.EventuallyWithin(time.Minute, func() bool {
			_, err := suite.Invoke("library_list", nil)
			return err == nil
		}) {
			t.Fatal("the server did not answer again after its container was started")
		}
	}
	t.Cleanup(start)

	out := suite.Call(t, "server_shutdown", map[string]any{"confirm": true, "even_if_busy": true})
	if !acctest.BoolOf(out["stopped"]) || !strings.Contains(acctest.Str(out["note"]), "stays down") {
		t.Errorf("server_shutdown = %v", out)
	}
	if info, err := suite.Invoke("server_info", nil); err == nil {
		t.Errorf("the server still answers after the shutdown: %v", info)
	}

	start()
	if now := acctest.Str(suite.Call(t, "server_info", nil)["version"]); now != version {
		t.Errorf("the server came back as version %q, and was %q", now, version)
	}
	if now := len(acctest.Rows(t, suite.Call(t, "library_list", nil)["libraries"], "libraries")); now != libraries {
		t.Errorf("the server came back with %d libraries, and had %d", now, libraries)
	}
}
