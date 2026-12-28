package tools

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// usersFake is a server whose first administrator, home, is not the person
// the instance is for.
func usersFake(t *testing.T) *fakeServer {
	t.Helper()

	f := newFakeServer(t)
	admin := map[string]any{"IsAdministrator": true, "EnableAllFolders": true}
	f.mux.HandleFunc("GET /Users/Query", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, page(
			map[string]any{"Id": "h1", "Name": "home", "Policy": admin},
			map[string]any{"Id": "t1", "Name": "tom", "Policy": admin},
			map[string]any{"Id": "l1", "Name": "lera", "Policy": map[string]any{"EnableAllFolders": true}},
		))
	})
	f.mux.HandleFunc("GET /Library/VirtualFolders/Query", func(w http.ResponseWriter, _ *http.Request) { writeJSON(t, w, page()) })

	return f
}

func userNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()

	out, refusal := callTool(t, cs, "user_list", map[string]any{})
	if refusal != "" {
		t.Fatal(refusal)
	}
	users := objects(t, out["users"], "users")
	names := make([]string, 0, len(users))
	for _, u := range users {
		names = append(names, fmt.Sprint(u["name"]))
	}

	return names
}

func TestUserDefaultsToConfigured(t *testing.T) {
	t.Parallel()

	cs := session(t, usersFake(t), Options{User: "tom"})
	if out, refusal := callTool(t, cs, "user_get", map[string]any{}); refusal != "" || out["name"] != "tom" {
		t.Errorf("user_get with no user = %v %q, want tom", out["name"], refusal)
	}
	if out, refusal := callTool(t, cs, "user_get", map[string]any{"user": "lera"}); refusal != "" || out["name"] != "lera" {
		t.Errorf("user_get lera = %v %q, want lera", out["name"], refusal)
	}
	if got := userNames(t, cs); len(got) != 3 {
		t.Errorf("user_list = %v, want every account", got)
	}
}

func TestUserOnlyRefusesOthers(t *testing.T) {
	t.Parallel()

	cs := session(t, usersFake(t), Options{User: "lera", UserOnly: true})
	if out, refusal := callTool(t, cs, "user_get", map[string]any{}); refusal != "" || out["name"] != "lera" {
		t.Errorf("user_get with no user = %v %q, want lera", out["name"], refusal)
	}
	if out, refusal := callTool(t, cs, "user_get", map[string]any{"user": "LERA"}); refusal != "" || out["name"] != "lera" {
		t.Errorf("user_get LERA = %v %q, want lera", out["name"], refusal)
	}
	for _, other := range []string{"tom", "h1"} {
		if _, refusal := callTool(t, cs, "user_get", map[string]any{"user": other}); !strings.Contains(refusal, "only for lera") {
			t.Errorf("user_get %s: refusal %q, want only for lera", other, refusal)
		}
	}
	if got := userNames(t, cs); len(got) != 1 || got[0] != "lera" {
		t.Errorf("user_list = %v, want [lera]", got)
	}
}

// With user-only the tools that show every account side by side, and the log of
// what everyone did, are kept to the one account too.
func TestUserOnlyNarrowsOptionsAndActivity(t *testing.T) {
	t.Parallel()

	f := usersFake(t)
	f.mux.HandleFunc("GET /System/ActivityLog/Entries", activityLog(t, time.Now().Add(-time.Hour), 3, func(i int) map[string]any {
		return map[string]any{"Name": []string{"home", "tom", "lera"}[i] + " is playing Dune on TV", "Type": "playback.start"}
	}))
	cs := session(t, f, Options{User: "lera", UserOnly: true, Toolsets: []string{"all"}})

	if got := fmt.Sprint(mustCall(t, cs, "user_options", map[string]any{})["users"]); got != "[lera]" {
		t.Errorf("user_options compares %v, want [lera]", got)
	}
	mustRefuse(t, cs, "user_options", map[string]any{"users": []any{"tom"}})

	out := mustCall(t, cs, "server_activity", map[string]any{})
	entries := objects(t, out["entries"], "entries")
	if out["user"] != "lera" || len(entries) != 1 || !strings.HasPrefix(fmt.Sprint(entries[0]["summary"]), "lera ") {
		t.Errorf("server_activity = user %v, entries %v, want lera's one", out["user"], entries)
	}
	mustRefuse(t, cs, "server_activity", map[string]any{"user": "tom"})
}

func TestUserOnlyRefusesEditingOthers(t *testing.T) {
	t.Parallel()

	cs := session(t, usersFake(t), Options{User: "lera", UserOnly: true, Toolsets: []string{"all"}, EnableWrite: true})
	if msg := mustRefuse(t, cs, "user_edit", map[string]any{"user": "tom", "password": "hunter2hunter2"}); !strings.Contains(msg, "only for lera") {
		t.Errorf("user_edit tom: refusal %q, want only for lera", msg)
	}
}

func TestUserOnlyNeedsUser(t *testing.T) {
	t.Parallel()

	srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	if _, err := RegisterAll(srv, usersFake(t).client(t), Options{UserOnly: true}); err == nil {
		t.Error("RegisterAll with user-only and no user: no error")
	}
}
