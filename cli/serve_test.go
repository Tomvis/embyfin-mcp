package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/katbyte/embyfin-mcp/tools"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

const (
	testToken  = "s3cret"
	testListen = ":8080"
)

// serving is how the tool serves with the arguments given, as the binary reads them.
func serving(t *testing.T, args ...string) server.Options {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	if err := root.ParseFlags(args); err != nil {
		t.Fatal(err)
	}

	return f.Serve
}

// Serving itself is go-kt's, tested there. What is this tool's own is what it hands over: the flags, and the names an operator and a client are told.
func TestServeOptions(t *testing.T) {
	t.Parallel()

	if got, want := serving(t, "--listen", testListen, "--auth-token", testToken, "--allow-no-auth"), (server.Options{Listen: testListen, AuthToken: testToken, AllowNoAuth: true, Name: toolName, EnvPrefix: "EMBYFIN"}); got != want {
		t.Errorf("serving = %+v, want %+v", got, want)
	}
}

// A client that connects is told what holds for every tool, in go-kt's words, and then what this server adds of its own.
func TestAClientIsToldTheInstructions(t *testing.T) {
	t.Parallel()

	st, ct := mcp.NewInMemoryTransports()
	if _, err := newServer().Connect(t.Context(), st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	told := cs.InitializeResult().Instructions
	if !strings.HasPrefix(told, server.DefaultInstructions) {
		t.Errorf("the instructions do not start with what every server says: %q", told)
	}
	for _, own := range tools.Instructions {
		if !strings.Contains(told, own) {
			t.Errorf("the instructions leave out %q", own)
		}
	}
}

// The health probe has to stay outside the auth check, or a container with a token configured never becomes healthy; the MCP endpoint is behind it,
// and a client sent away is told whose token it lacks.
func TestServeRoutes(t *testing.T) {
	t.Parallel()

	srv := mcp.NewServer(&mcp.Implementation{Name: "embyfin-mcp", Version: "test"}, nil)
	routes := server.Handler(srv, serving(t, "--auth-token", testToken))

	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, server.HealthPath, http.NoBody))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Errorf("%s with a token configured = %d %q, want 200 ok", server.HealthPath, rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	routes.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, server.Path, strings.NewReader("{}")))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("%s without a token = %d, want 401", server.Path, rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, "Bearer") || !strings.Contains(got, "embyfin-mcp") {
		t.Errorf("WWW-Authenticate = %q, want a Bearer challenge naming embyfin-mcp", got)
	}
}

// --listen with no bearer token is an open port, so it is refused unless the operator said so in as many words, and the refusal names this tool's own
// variables.
func TestServeNeedsAnAuthToken(t *testing.T) {
	t.Parallel()

	if err := server.CheckAuth(serving(t, "--listen", testListen)); err == nil {
		t.Error("no token and no --allow-no-auth was not refused")
	} else if !strings.Contains(err.Error(), "EMBYFIN_AUTH_TOKEN") || !strings.Contains(err.Error(), "EMBYFIN_ALLOW_NO_AUTH") {
		t.Errorf("the refusal does not say how to fix it: %v", err)
	}
	if err := server.CheckAuth(serving(t, "--listen", testListen, "--allow-no-auth")); err != nil {
		t.Errorf("--allow-no-auth was refused: %v", err)
	}
	if err := server.CheckAuth(serving(t, "--listen", testListen, "--auth-token", testToken)); err != nil {
		t.Errorf("a token was refused: %v", err)
	}
}
