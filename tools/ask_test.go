package tools

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// person is a client whose user answers every question the same way, and what they were asked.
type person struct {
	mu        sync.Mutex
	action    string
	questions []string
}

func (a *person) seen() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	return slices.Clone(a.questions)
}

// askingSession is a session on every tool the options register, from a client that can put a question to its user.
func askingSession(t *testing.T, f *fakeServer, opts Options, action string) (*mcp.ClientSession, *person) {
	t.Helper()

	a := &person{action: action}
	srv := fixedServer()
	opts.Toolsets = []string{"all"}
	if _, err := RegisterAll(srv, f.client(t), opts); err != nil {
		t.Fatal(err)
	}

	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, &mcp.ClientOptions{ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.questions = append(a.questions, req.Params.Message)

		return &mcp.ElicitResult{Action: a.action}, nil
	}})
	cs, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	return cs, a
}

// --ask registers nothing: whatever the other flags register that writes or deletes asks, and without --enable-write it is refused.
func TestAskCoversWhatTheOtherFlagsLoad(t *testing.T) {
	t.Parallel()

	described := func(opts Options) (asking, all []string) {
		opts.Toolsets = []string{"all"}
		list, err := Describe(opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, ti := range list {
			all = append(all, ti.Name)
			if ti.Asks != (opts.Ask && ti.Kind != "read") {
				t.Errorf("%s is a %s tool and asks = %v, with --ask %v", ti.Name, ti.Kind, ti.Asks, opts.Ask)
			}
			if ti.Asks {
				asking = append(asking, ti.Name)
			}
		}

		return asking, all
	}

	// beside --enable-write: the tools there are without it, the writes asking, and no delete tool
	_, usual := described(Options{EnableWrite: true})
	asking, all := described(Options{EnableWrite: true, Ask: true})
	if !slices.Equal(all, usual) || !slices.Contains(asking, "item_edit") || slices.Contains(all, "item_delete") {
		t.Errorf("--ask registers %d tools where %d are registered without it, and asks about %v", len(all), len(usual), asking)
	}

	// beside --enable-delete: the delete tools too, asking
	_, everything := described(Options{EnableWrite: true, EnableDelete: true})
	asking, all = described(Options{EnableWrite: true, Ask: true, EnableDelete: true})
	if !slices.Equal(all, everything) || !slices.Contains(asking, "item_delete") || !slices.Contains(asking, "item_edit") {
		t.Errorf("--ask --enable-delete registers %d of %d tools and asks about %v", len(all), len(everything), asking)
	}

	// with nothing loaded that changes there is nothing to ask about, and a delete is a change: each is refused wherever the tools are chosen
	for _, alone := range []Options{{Ask: true, Toolsets: []string{"all"}}, {EnableDelete: true, Toolsets: []string{"all"}}} {
		if _, err := Describe(alone); err == nil || !strings.Contains(err.Error(), "needs --enable-write (EMBYFIN_ENABLE_WRITE=true)") {
			t.Errorf("describing %+v = %v, want it refused", alone, err)
		}

		if _, err := RegisterAll(fixedServer(), newTestClient(t), alone); err == nil || !strings.Contains(err.Error(), "needs --enable-write (EMBYFIN_ENABLE_WRITE=true)") {
			t.Errorf("registering %+v = %v, want it refused", alone, err)
		}
	}
}

// A call of a tool that asks runs on a yes and on nothing else, and the person is shown the tool and what it was called with.
func TestAToolThatAsksWaitsForAYes(t *testing.T) {
	t.Parallel()

	// no: the account stays
	s := newAccountServer(t)
	cs, a := askingSession(t, s.fakeServer, Options{EnableWrite: true, Ask: true, EnableDelete: true}, "decline")
	msg := mustRefuse(t, cs, "user_delete", map[string]any{"user": "alice", "confirm": true})
	if !strings.Contains(msg, "did not say yes") || !slices.Equal(s.names(), []string{"root", "alice"}) {
		t.Errorf("a declined user_delete = %q, leaving %v", msg, s.names())
	}
	if q := a.seen(); len(q) != 1 || !strings.Contains(q[0], "user_delete") || !strings.Contains(q[0], "deletes") || !strings.Contains(q[0], "alice") {
		t.Errorf("the person was asked %q", q)
	}

	// a tool the flags let in already is not asked about, and nor is a call that only says what it would delete
	mustCall(t, cs, "user_list", nil)
	if preview := mustRefuse(t, cs, "user_delete", map[string]any{"user": "alice"}); !strings.Contains(preview, "without confirm=true") {
		t.Errorf("user_delete without confirm = %q", preview)
	}
	if q := a.seen(); len(q) != 1 {
		t.Errorf("a read or a preview asked the person: %q", q)
	}

	// yes: it runs
	s = newAccountServer(t)
	cs, a = askingSession(t, s.fakeServer, Options{EnableWrite: true, Ask: true, EnableDelete: true}, "accept")
	if out := mustCall(t, cs, "user_delete", map[string]any{"user": "alice", "confirm": true}); out["deleted"] != "alice" || !slices.Equal(s.names(), []string{"root"}) {
		t.Errorf("an accepted user_delete = %v, leaving %v", out, s.names())
	}
	if q := a.seen(); len(q) != 1 {
		t.Errorf("one call asked the person %d times: %q", len(q), q)
	}

	// a client with no way to ask is refused, and nothing is deleted
	s = newAccountServer(t)
	msg = mustRefuse(t, session(t, s.fakeServer, Options{EnableWrite: true, Ask: true, EnableDelete: true}), "user_delete", map[string]any{"user": "alice", "confirm": true})
	if !strings.Contains(msg, "cannot ask its user") || !slices.Equal(s.names(), []string{"root", "alice"}) {
		t.Errorf("user_delete from a client that cannot ask = %q, leaving %v", msg, s.names())
	}
}

// What the person is asked, word for word, so a change to it is seen.
func TestTheQuestionAPersonIsAsked(t *testing.T) {
	t.Parallel()

	s := newAccountServer(t)
	cs, a := askingSession(t, s.fakeServer, Options{EnableWrite: true, Ask: true, EnableDelete: true}, "decline")
	mustRefuse(t, cs, "user_delete", map[string]any{"user": "alice", "confirm": true})
	mustRefuse(t, cs, "user_edit", map[string]any{"user": "alice", "password": "hunter2hunter2"})
	mustRefuse(t, cs, "user_create", map[string]any{"name": "bob", "password": "hunter2hunter2"})

	for _, q := range a.seen() {
		t.Log(q)
		if strings.Contains(q, "hunter2") {
			t.Errorf("the question shows a password: %q", q)
		}
	}
}

// A write tool that deletes on some calls only refuses such a call before the person is asked when deletes are off, and when they are on says what is
// at stake in that very call.
func TestACallThatCannotRunIsNotAskedAbout(t *testing.T) {
	t.Parallel()

	s := newTaskServer(t)
	cs, a := askingSession(t, s.fakeServer, Options{EnableWrite: true, Ask: true}, "accept")
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"task_run", map[string]any{"task": "Clean cache"}, `refusing to start "Clean cache" (Maintenance) without --enable-delete`},
		{"task_run", map[string]any{"task": "Backup"}, `no task named "Backup"`},
		{"task_run", map[string]any{"task": "t1", "bogus": 1}, "task_run takes task"},
		{"task_edit", map[string]any{"task": "Back up", "triggers": []any{"daily 03:00"}}, `refusing to give "Back up" (Maintenance: Writes a backup) a trigger without --enable-delete`},
		{"task_edit", map[string]any{"task": "t3", "triggers": []any{"hourly"}}, `trigger "hourly" is not one this reads`},
		{"library_edit", map[string]any{"library": "Movies", "remove_paths": []string{"/media/old"}}, "refusing to take /media/old out of Movies without --enable-delete"},
	} {
		if msg := mustRefuse(t, cs, c.tool, c.args); !strings.Contains(msg, c.want) {
			t.Errorf("%s %v refused with %q, want %q", c.tool, c.args, msg, c.want)
		}
	}
	if q := a.seen(); len(q) != 0 {
		t.Errorf("the person was asked about a call that could not run: %q", q)
	}

	// with deletes on each is asked about, with what this call puts at stake
	cs, a = askingSession(t, s.fakeServer, Options{EnableWrite: true, Ask: true, EnableDelete: true}, "decline")
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"task_run", map[string]any{"task": "t1"}, "The library scan drops every item whose file is gone."},
		{"task_run", map[string]any{"task": "Clean cache"}, "It cannot be undone: Clean cache (Maintenance)."},
		{"task_edit", map[string]any{"task": "Back up", "triggers": []any{"daily 03:00"}}, "Nothing starts it now, and it cannot be undone: Back up (Maintenance: Writes a backup)."},
		{"task_edit", map[string]any{"task": "t3", "triggers": []any{"daily 03:00"}}, "It can change or remove what is there."},
		{"library_edit", map[string]any{"library": "Movies", "remove_paths": []string{"/media/old"}}, "Every item under a folder taken out is dropped. The files stay."},
		{"library_edit", map[string]any{"library": "Movies", "name": "Films"}, "It can change or remove what is there."},
	} {
		mustRefuse(t, cs, c.tool, c.args)

		q := a.seen()
		if asked := q[len(q)-1]; !strings.Contains(asked, c.want) {
			t.Errorf("%s %v asked %q, want it to say %q", c.tool, c.args, asked, c.want)
		}
	}
	for _, q := range a.seen() {
		t.Log(q)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.posted) != 0 {
		t.Errorf("the server was sent triggers %d times by calls that were refused", len(s.posted))
	}
}

// The tools that take confirm are the ones known to change nothing without it: the registry is told so (Config.Confirm), and runs such a call without
// asking the person. A new tool with a confirm argument has to honour it the same way before it is added here.
func TestTheToolsThatTakeConfirm(t *testing.T) {
	t.Parallel()

	listed, err := session(t, newFakeServer(t), Options{EnableWrite: true, EnableDelete: true}).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	var takes []string
	for _, tool := range listed.Tools {
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("%s: input schema is %T", tool.Name, tool.InputSchema)
		}
		properties, ok := schema["properties"].(map[string]any)
		if ok && properties["confirm"] != nil {
			takes = append(takes, tool.Name)
		}
	}
	slices.Sort(takes)

	if want := []string{"collection_delete", "item_artwork_delete", "item_delete", "item_lyrics_delete", "item_orphans_delete", "item_subtitle_delete", "library_delete", "playlist_delete", "plugin_uninstall", "server_backup_restore", "server_device_delete", "server_key_revoke", "server_shutdown", "user_delete"}; !slices.Equal(takes, want) {
		t.Errorf("the tools that take confirm are %v, want %v", takes, want)
	}
}
