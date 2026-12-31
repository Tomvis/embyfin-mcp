//go:build acceptance

package tools_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// user_options_edit changes a right by the server's own name for it, on every account named, and the server holds it: what it answers as was and now is
// what user_get then reads, the same call again changes nothing, and what it will not change is refused before anything is sent.
//
// The two servers name their stream limit differently, so the number is asked for by each one's own name.
func TestAccountRightsChangedByName(t *testing.T) {
	password := os.Getenv("EMBYFIN_TEST_PASSWORD")
	if password == "" {
		t.Skip("EMBYFIN_TEST_PASSWORD is not set")
	}
	accounts := []string{"zzyzxrightsa", "zzyzxrightsb"}
	t.Cleanup(func() {
		for _, u := range acctest.Rows(t, suite.Call(t, "user_list", nil)["users"], "users") {
			if slices.Contains(accounts, acctest.Str(u["name"])) {
				suite.Call(t, "user_delete", map[string]any{"user": acctest.Str(u["name"]), "confirm": true})
			}
		}
	})
	limit := "SimultaneousStreamLimit"
	if isJellyfin() {
		limit = "MaxActiveSessions"
	}

	for _, account := range accounts {
		suite.Call(t, "user_create", map[string]any{"name": account, "password": password})
	}
	// two switches turned to the other way from how a new account has them, so the test does not lean on either server's defaults
	before := acctest.Object(t, suite.Call(t, "user_get", map[string]any{"user": accounts[0]})["policy"], "policy")
	manages, hidden := !acctest.BoolOf(before["EnableLiveTvManagement"]), !acctest.BoolOf(before["IsHidden"])
	asked := map[string]any{"EnableLiveTvManagement": manages, "policy.ishidden": hidden, limit: 2}

	changed := acctest.Rows(t, suite.Call(t, "user_options_edit", map[string]any{"users": []any{accounts[0], accounts[1]}, "options": asked})["accounts"], "accounts")
	if len(changed) != len(accounts) {
		t.Fatalf("user_options_edit answered %d accounts, want %d: %v", len(changed), len(accounts), changed)
	}
	for i, account := range changed {
		rows := acctest.Rows(t, account["changed"], "changed")
		names := make([]string, 0, len(rows))
		for _, row := range rows {
			names = append(names, acctest.Str(row["option"]))
		}
		// each by the server's own name, whatever case and with or without Policy. it was asked in
		if acctest.Str(account["name"]) != accounts[i] || !slices.Equal(names, []string{"EnableLiveTvManagement", "IsHidden", limit}) || account["unchanged"] != nil {
			t.Fatalf("user_options_edit on %s = %v, want the three settings changed and none unchanged", accounts[i], account)
		}
		if !acctest.IsBool(rows[0]["was"], !manages) || !acctest.IsBool(rows[0]["now"], manages) || !acctest.IsBool(rows[1]["was"], !hidden) || !acctest.IsBool(rows[1]["now"], hidden) || acctest.Num(t, rows[2]["now"], "now") != 2 {
			t.Errorf("user_options_edit on %s changed %v, want live TV management now %v, hidden now %v and the limit now 2", accounts[i], rows, manages, hidden)
		}

		// and the server holds it, read by the tool that names these
		got := suite.Call(t, "user_get", map[string]any{"user": accounts[i]})
		if policy := acctest.Object(t, got["policy"], "policy"); acctest.BoolOf(got["live_tv_management"]) != manages || acctest.BoolOf(policy["IsHidden"]) != hidden || acctest.Num(t, got["stream_limit"], "stream_limit") != 2 {
			t.Errorf("user_get of %s after the change = %v", accounts[i], got)
		}
	}

	// the same again sends nothing
	for _, account := range acctest.Rows(t, suite.Call(t, "user_options_edit", map[string]any{"users": []any{accounts[0], accounts[1]}, "options": asked})["accounts"], "accounts") {
		if rows := acctest.RowsOf(account["changed"]); len(rows) != 0 || len(acctest.Strs(t, account["unchanged"], "unchanged")) != 3 {
			t.Errorf("the same call again on %s = %v, want nothing changed and three settings unchanged", acctest.Str(account["name"]), account)
		}
	}

	// what it refuses, each before anything is sent
	for _, refused := range []struct {
		options map[string]any
		says    string
	}{
		{map[string]any{"NoSuchSetting": true}, "has no setting named NoSuchSetting"},
		{map[string]any{"EnableAllFolders": false}, "is not changed here"},
		{map[string]any{"IsHidden": "yes"}, "true, false or a whole number"},
		{map[string]any{"IsHidden": 1}, "not the same kind of value"},
		{map[string]any{"IsAdministrator": true, "IsHidden": !hidden}, "confirm_admin=true"},
	} {
		if msg := suite.CallErr(t, "user_options_edit", map[string]any{"users": []any{accounts[0]}, "options": refused.options}); !strings.Contains(msg, refused.says) || !strings.Contains(strings.ToLower(msg), "nothing was changed") {
			t.Errorf("user_options_edit with %v = %q, want it to say %q and that nothing was changed", refused.options, msg, refused.says)
		}
	}
	if msg := suite.CallErr(t, "user_options_edit", map[string]any{"users": []any{accounts[0], "zzyzxnobody"}, "options": map[string]any{"IsHidden": !hidden}}); !strings.Contains(msg, "Nothing was changed") {
		t.Errorf("user_options_edit naming an account there is not = %q", msg)
	}
	if policy := acctest.Object(t, suite.Call(t, "user_get", map[string]any{"user": accounts[0]})["policy"], "policy"); acctest.BoolOf(policy["IsHidden"]) != hidden || acctest.BoolOf(policy["IsAdministrator"]) {
		t.Errorf("after the refusals %s is hidden %v and administrator %v, want %v and false", accounts[0], policy["IsHidden"], policy["IsAdministrator"], hidden)
	}
}
