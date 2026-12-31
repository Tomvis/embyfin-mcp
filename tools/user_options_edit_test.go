package tools

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

// rightsServer is the canned Emby the account tools are tested on, with a third account and the rights user_options_edit is asked to change.
func rightsServer(t *testing.T) *accountServer {
	t.Helper()

	s := newAccountServer(t)
	s.users = append(s.users, map[string]any{"Id": "u3", "Name": "bob", "HasPassword": true, "Policy": map[string]any{"EnableAllFolders": true, "EnabledFolders": []any{}}})
	for _, u := range s.users {
		policy, ok := u["Policy"].(map[string]any)
		if !ok {
			t.Fatalf("the canned account %v has no policy", u["Name"])
		}
		maps.Copy(policy, map[string]any{"IsAdministrator": u["Name"] == "root", "IsDisabled": false, "IsHidden": false, "EnableSubtitleDownloading": true, "EnableLiveTvManagement": u["Name"] != "bob", "SimultaneousStreamLimit": 0, "AuthenticationProviderId": "default", "PolicyFromANewerServer": "kept"})
	}

	return s
}

// The rights named are written over on each account named and on no other, by the server's own names whatever the case they were asked in, the rest
// of each policy going back as it came; the answer holds each as it was and as the server has it after, and what an account already had is not sent.
func TestUserOptionsEdit(t *testing.T) {
	t.Parallel()

	s := rightsServer(t)
	cs := session(t, s.fakeServer, Options{EnableWrite: true})

	out := mustCall(t, cs, "user_options_edit", map[string]any{"users": []string{"alice", "u3"}, "options": map[string]any{"Policy.enablesubtitledownloading": false, "EnableLiveTvManagement": false, "SimultaneousStreamLimit": 2}})
	accounts := objects(t, out["accounts"], "accounts")
	if len(accounts) != 2 || accounts[0]["name"] != "alice" || accounts[1]["name"] != "bob" {
		t.Fatalf("user_options_edit = %v, want alice then bob", out)
	}

	changed := func(account map[string]any) []string {
		rows := objects(t, account["changed"], "changed")
		got := make([]string, 0, len(rows))
		for _, row := range rows {
			got = append(got, text(row["option"])+" "+strings.TrimSpace(string(mustJSON(t, row["was"])))+"->"+strings.TrimSpace(string(mustJSON(t, row["now"]))))
		}

		return got
	}
	if got, want := changed(accounts[0]), []string{"EnableLiveTvManagement true->false", "EnableSubtitleDownloading true->false", "SimultaneousStreamLimit 0->2"}; !slices.Equal(got, want) {
		t.Errorf("alice changed = %v, want %v", got, want)
	}
	// bob could not manage live television to begin with, so that is not sent and is said
	if got, want := changed(accounts[1]), []string{"EnableSubtitleDownloading true->false", "SimultaneousStreamLimit 0->2"}; !slices.Equal(got, want) || !slices.Equal(texts(accounts[1]["unchanged"]), []string{"EnableLiveTvManagement"}) {
		t.Errorf("bob changed = %v, unchanged = %v, want %v and EnableLiveTvManagement", got, accounts[1]["unchanged"], want)
	}

	if len(s.bodies["policy"]) != 2 {
		t.Fatalf("the policy was sent %d times, want once an account changed", len(s.bodies["policy"]))
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(s.bodies["policy"][0]), &sent); err != nil {
		t.Fatal(err)
	}
	if boolean(t, sent["EnableSubtitleDownloading"], "EnableSubtitleDownloading") || sent["SimultaneousStreamLimit"] != float64(2) || sent["PolicyFromANewerServer"] != "kept" || !boolean(t, sent["EnableRemoteAccess"], "EnableRemoteAccess") || len(texts(sent["EnabledFolders"])) != 1 {
		t.Errorf("alice's policy was sent as %v, want the three changed and the rest kept", sent)
	}

	// asked again, every account has it all as asked: nothing is sent
	out = mustCall(t, cs, "user_options_edit", map[string]any{"users": []string{"alice", "bob"}, "options": map[string]any{"EnableSubtitleDownloading": false}})
	for _, account := range objects(t, out["accounts"], "accounts") {
		if len(objects(t, account["changed"], "changed")) != 0 || !slices.Equal(texts(account["unchanged"]), []string{"EnableSubtitleDownloading"}) {
			t.Errorf("asked again, %v = %v", account["name"], account)
		}
	}
	if len(s.bodies["policy"]) != 2 {
		t.Errorf("a change every account already had was sent: %d policy writes", len(s.bodies["policy"]))
	}
}

// Everything is checked before anything is sent: one bad account, name or value among several refuses the whole call.
func TestUserOptionsEditRefuses(t *testing.T) {
	t.Parallel()

	s := rightsServer(t)
	cs := session(t, s.fakeServer, Options{EnableWrite: true})

	off := map[string]any{"EnableSubtitleDownloading": false}
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"users": []string{}, "options": off}, "users is required"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{}}, "options is required"},
		{map[string]any{"users": []string{"alice", "nobody"}, "options": off}, `no user named "nobody"`},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"EnableSubtitleDownloading": false, "EnableTeleportation": true}}, "alice: has no setting named EnableTeleportation: this server keeps EnableLiveTvManagement, EnableRemoteAccess, EnableSubtitleDownloading, IsAdministrator, IsDisabled, IsHidden, SimultaneousStreamLimit"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"EnableSubtitleDownloading": 1}}, "not the same kind of value"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"SimultaneousStreamLimit": true}}, "not the same kind of value"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"SimultaneousStreamLimit": 1.5}}, "a whole one"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"SimultaneousStreamLimit": -1}}, "never less than 0"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"AuthenticationProviderId": "other"}}, "true, false or a whole number"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"EnabledFolders": true}}, "user_edit's libraries"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"Policy.MaxParentalRating": 7}}, "user_edit's max_rating"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"Configuration.SubtitleMode": true}}, "only what an administrator lets an account do"},
		{map[string]any{"users": []string{"alice"}, "options": map[string]any{"IsAdministrator": true}}, "without confirm_admin=true"},
		{map[string]any{"users": []string{"root"}, "options": map[string]any{"IsDisabled": true}}, "both servers refuse to switch one off"},
		{map[string]any{"users": []string{"root"}, "options": map[string]any{"IsAdministrator": false}}, "no administrator that can sign in"},
	} {
		if msg := mustRefuse(t, cs, "user_options_edit", tc.args); !strings.Contains(msg, tc.want) || !strings.Contains(msg, "othing was changed") {
			t.Errorf("user_options_edit %v = %q, want %q in it, and that nothing was changed", tc.args, msg, tc.want)
		}
	}
	if sent := len(s.bodies["policy"]); sent != 0 {
		t.Fatalf("a refused user_options_edit sent the policy %d times", sent)
	}

	// a second administrator is made with confirm_admin, and then the first can be unmade, but never both in one call
	mustCall(t, cs, "user_options_edit", map[string]any{"users": []string{"alice"}, "options": map[string]any{"IsAdministrator": true}, "confirm_admin": true})
	if msg := mustRefuse(t, cs, "user_options_edit", map[string]any{"users": []string{"root", "alice"}, "options": map[string]any{"IsAdministrator": false}}); !strings.Contains(msg, "no administrator that can sign in") {
		t.Errorf("unmaking every administrator at once = %q", msg)
	}
	out := mustCall(t, cs, "user_options_edit", map[string]any{"users": []string{"root"}, "options": map[string]any{"IsAdministrator": false}})
	if rows := objects(t, objects(t, out["accounts"], "accounts")[0]["changed"], "changed"); len(rows) != 1 || rows[0]["option"] != "IsAdministrator" || boolean(t, rows[0]["now"], "now") {
		t.Errorf("unmaking one of two administrators = %v", out)
	}
}

// user_get answers the rights a caller asks about most by plain names, each read from the server's own document and left out when it keeps no such
// setting; server_info says which address it is talking to, without a password written into it.
func TestUserGetRightsAndServerAddress(t *testing.T) {
	t.Parallel()

	s := rightsServer(t)
	cs := session(t, s.fakeServer, Options{})

	out := mustCall(t, cs, "user_get", map[string]any{"user": "bob"})
	if boolean(t, out["live_tv_management"], "live_tv_management") || !boolean(t, out["subtitle_downloads"], "subtitle_downloads") {
		t.Errorf("user_get bob = %v, want no live TV management and subtitle downloads", out)
	}
	for _, absent := range []string{"live_tv", "shares_own_items"} {
		if _, there := out[absent]; there {
			t.Errorf("user_get answered %s = %v for a server that keeps no such setting", absent, out[absent])
		}
	}

	if got := addressOf("https://name:s3cret@emby.example:8920/emby?api_key=abc"); got != "https://emby.example:8920/emby" {
		t.Errorf("addressOf = %q, want it without the name, password and key", got)
	}
}
