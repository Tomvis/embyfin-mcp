package tools

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// optionAccounts is three made-up accounts as Emby lists them: an administrator who may change its own password and two who may not, one of
// them held to a rating the others have none of. The first holds what a real one can and no answer may: its PIN.
func optionAccounts() []map[string]any {
	account := func(name, id string, admin bool, streams int, mode string) map[string]any {
		return map[string]any{"Id": id, "Name": name, "Policy": map[string]any{
			"IsAdministrator": admin, "EnableUserPreferenceAccess": admin, "EnableMediaPlayback": true, "SimultaneousStreamLimit": streams, "EnabledFolders": []string{}, "PolicyFromANewerServer": "plugh", "NotSet": nil,
		}, "Configuration": map[string]any{"SubtitleMode": mode, "EnableNextEpisodeAutoPlay": true, "ProfilePin": "4321"}}
	}

	thud := account("thud", "u3", false, 2, "Smart")
	if policy, ok := thud["Policy"].(map[string]any); ok {
		policy["MaxParentalRating"] = 7
	}

	return []map[string]any{account("Quux", "u1", true, 0, "Default"), account("plugh", "u2", false, 2, "Smart"), thud}
}

func accountOptionServer(t *testing.T) *fakeServer {
	t.Helper()

	f := newFakeServer(t)
	f.mux.HandleFunc("GET /Users/Query", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, page(optionAccounts()...))
	})
	f.mux.HandleFunc("GET /Library/VirtualFolders/Query", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, page())
	})

	return f
}

// valueUsers is the accounts a row gives each value to, in the row's order, each as "<value>: <names>".
func valueUsers(t *testing.T, row map[string]any) []string {
	t.Helper()

	values := objects(t, row["values"], "values")
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, strings.TrimSpace(string(mustJSON(t, v["value"])))+": "+strings.Join(texts(v["users"]), ","))
	}

	return out
}

// Every setting the server sends for an account is a row: one value where the accounts agree, and where they differ each value with the
// accounts that have it, the value most have first. An account with no value for a setting another has differs from it. A PIN is never given.
func TestUserOptionsSideBySide(t *testing.T) {
	t.Parallel()

	out := mustCall(t, session(t, accountOptionServer(t), Options{}), "user_options", map[string]any{})
	names, rows := optionRows(t, out)
	if out["backend"] != "emby" || !slices.Equal(texts(out["users"]), []string{"Quux", "plugh", "thud"}) {
		t.Fatalf("users = %v on %v", out["users"], out["backend"])
	}
	// the ones that differ lead, by name, then the rest by name
	if want := []string{"Configuration.SubtitleMode", "Policy.EnableUserPreferenceAccess", "Policy.IsAdministrator", "Policy.MaxParentalRating", "Policy.SimultaneousStreamLimit", "Configuration.EnableNextEpisodeAutoPlay", "Policy.EnableMediaPlayback", "Policy.EnabledFolders", "Policy.PolicyFromANewerServer"}; !slices.Equal(names, want) {
		t.Errorf("rows = %v\nwant   %v", names, want)
	}
	if number(t, out["differing"], "differing") != 5 || number(t, out["alike"], "alike") != 4 {
		t.Errorf("%v differing, %v alike", out["differing"], out["alike"])
	}

	// who may change their own password, in one row: the two who may not first, being the most
	if got, want := valueUsers(t, rows["Policy.EnableUserPreferenceAccess"]), []string{"false: plugh,thud", "true: Quux"}; !slices.Equal(got, want) || rows["Policy.EnableUserPreferenceAccess"]["value"] != nil {
		t.Errorf("a switch they differ on = %v, want %v", got, want)
	}
	if got, want := valueUsers(t, rows["Policy.SimultaneousStreamLimit"]), []string{"2: plugh,thud", "0: Quux"}; !slices.Equal(got, want) {
		t.Errorf("a number they differ on = %v, want %v", got, want)
	}
	// one account is held to a rating and the others to none: that is a difference, and says who has none
	if row := rows["Policy.MaxParentalRating"]; !slices.Equal(valueUsers(t, row), []string{"7: thud"}) || !slices.Equal(texts(row["unset"]), []string{"Quux", "plugh"}) {
		t.Errorf("a setting one account has and the others have no value for = %v", row)
	}
	if row := rows["Policy.EnableMediaPlayback"]; !boolean(t, row["value"], "value") || row["values"] != nil || row["unset"] != nil {
		t.Errorf("a switch every account has on = %v", row)
	}
	// a setting this client has never heard of is listed like any other
	if row := rows["Policy.PolicyFromANewerServer"]; row["value"] != "plugh" {
		t.Errorf("a newer server's setting = %v", row)
	}
	for _, never := range []string{"4321", "ProfilePin", "NotSet"} {
		if strings.Contains(string(mustJSON(t, out)), never) {
			t.Errorf("the answer holds %q: %v", never, out)
		}
	}
}

// The table is narrowed to the accounts and the settings asked for, and to the ones that differ.
func TestUserOptionsNarrowed(t *testing.T) {
	t.Parallel()

	cs := session(t, accountOptionServer(t), Options{})
	out := mustCall(t, cs, "user_options", map[string]any{"options": []any{"preferenceACCESS", " subtitle "}})
	if names, _ := optionRows(t, out); !slices.Equal(names, []string{"Configuration.SubtitleMode", "Policy.EnableUserPreferenceAccess"}) {
		t.Errorf("two settings asked for = %v", names)
	}

	// by name in any case or by id, each once, in the server's order: the two alike in everything but the rating
	out = mustCall(t, cs, "user_options", map[string]any{"users": []any{"u3", "PLUGH", "thud"}, "differing": true})
	if names, _ := optionRows(t, out); !slices.Equal(texts(out["users"]), []string{"plugh", "thud"}) || !slices.Equal(names, []string{"Policy.MaxParentalRating"}) || number(t, out["alike"], "alike") != 8 {
		t.Errorf("two accounts, differing = %v of %v, %v alike", names, out["users"], out["alike"])
	}

	out = mustCall(t, cs, "user_options", map[string]any{"users": []any{"plugh", "thud"}, "options": []any{"Configuration."}, "differing": true})
	if names, _ := optionRows(t, out); len(names) != 0 || !strings.Contains(text(out["note"]), "the 2 accounts have every one of these 2 settings alike") {
		t.Errorf("nothing differing = %v, note %q", names, out["note"])
	}
	out = mustCall(t, cs, "user_options", map[string]any{"users": []any{"Quux"}})
	if names, _ := optionRows(t, out); len(names) != 8 || number(t, out["differing"], "differing") != 0 || !strings.Contains(text(out["note"]), "one account compared") {
		t.Errorf("one account = %v, note %q", names, out["note"])
	}
	out = mustCall(t, cs, "user_options", map[string]any{"options": []any{"no such setting"}})
	if names, _ := optionRows(t, out); len(names) != 0 || !strings.Contains(text(out["note"]), "no setting's name holds any of no such setting") {
		t.Errorf("a setting nothing has = %v, note %q", names, out["note"])
	}

	if msg := mustRefuse(t, cs, "user_options", map[string]any{"users": []any{"nobody"}}); !strings.Contains(msg, `no user named "nobody" or with that id (have: Quux, plugh, thud)`) {
		t.Errorf("an account that is not there = %q", msg)
	}
}

// user_get says whether the account may change its own password, and carries every other setting the server keeps for it under the server's own
// names, less its PIN.
func TestUserGetEverySetting(t *testing.T) {
	t.Parallel()

	cs := session(t, accountOptionServer(t), Options{})
	out := mustCall(t, cs, "user_get", map[string]any{"user": "quux"})
	policy, configuration := object(t, out["policy"], "policy"), object(t, out["configuration"], "configuration")
	if !boolean(t, out["can_change_password"], "can_change_password") || !boolean(t, policy["EnableUserPreferenceAccess"], "EnableUserPreferenceAccess") || policy["PolicyFromANewerServer"] != "plugh" || len(policy) != 6 {
		t.Errorf("an administrator's policy = %v, can_change_password %v", policy, out["can_change_password"])
	}
	if configuration["SubtitleMode"] != "Default" || len(configuration) != 2 || strings.Contains(string(mustJSON(t, out)), "4321") {
		t.Errorf("configuration = %v", configuration)
	}

	out = mustCall(t, cs, "user_get", map[string]any{"user": "thud"})
	if policy = object(t, out["policy"], "policy"); boolean(t, out["can_change_password"], "can_change_password") || policy["MaxParentalRating"] != 7.0 {
		t.Errorf("an account that may not change its password = %v, can_change_password %v", policy, out["can_change_password"])
	}
}
