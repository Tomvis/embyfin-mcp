//go:build acceptance

package embyfin_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/katbyte/embyfin-mcp/lib/sdkacc"
	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
)

// accounts is the ids of every account the server has.
func accounts(t *testing.T) []string {
	t.Helper()

	users, err := client.Users(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(users))
	for _, u := range users {
		out = append(out, u.ID)
	}

	return out
}

// The accounts are listed, and one is found by its name whatever case it is written in, or by its id.
func TestAccountsAreListedAndFound(t *testing.T) {
	ctx := server(t)

	if got := accounts(t); !slices.Contains(got, adminID) || !slices.Contains(got, aliceID) {
		t.Fatalf("the accounts = %v, want the administrator %s and the ordinary account %s among them", got, adminID, aliceID)
	}

	alice, err := client.ResolveUser(ctx, aliceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{alice.Name, "ALICE"} {
		if got, err := client.ResolveUser(ctx, name); err != nil || got.ID != aliceID {
			t.Errorf("the account named %q = %+v, %v; want %s", name, got, err, aliceID)
		}
	}
	if got, err := client.ResolveUser(ctx, "nobody-by-this-name"); err == nil {
		t.Errorf("an account nobody made was found: %+v", got)
	}
}

// Every account's settings are read as the server keeps them, by its own names: what each may do and what each has chosen, agreeing with the
// accounts as they are listed.
func TestEveryAccountsSettingsAreRead(t *testing.T) {
	ctx := server(t)

	users, err := client.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := client.UserSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings) != len(users) {
		t.Fatalf("settings for %d accounts, of the %d listed", len(settings), len(users))
	}

	for i := range users {
		u, s := &users[i], &settings[i]
		if s.ID != u.ID || s.Name != u.Name {
			t.Fatalf("settings %d are %s's (%s), and the account listed there is %s (%s)", i, s.Name, s.ID, u.Name, u.ID)
		}
		if s.Policy["IsAdministrator"] != u.Policy.IsAdministrator || s.Policy["EnableUserPreferenceAccess"] != u.Policy.EnableUserPreferenceAccess || s.Policy["EnableContentDeletion"] != u.Policy.EnableContentDeletion {
			t.Errorf("%s's policy = %v, and the account is listed as %+v", s.Name, s.Policy, u.Policy)
		}
		if s.Configuration["PlayDefaultAudioTrack"] != u.Preferences.PlayDefaultAudioTrack || s.Configuration["SubtitleMode"] != u.Preferences.SubtitleMode {
			t.Errorf("%s's configuration = %v, and the account is listed with %+v", s.Name, s.Configuration, u.Preferences)
		}
		// a new account may change its own password on both servers
		if len(s.Policy) < 30 || len(s.Configuration) < 10 || !u.Policy.EnableUserPreferenceAccess {
			t.Errorf("%s has %d permissions and %d preferences, EnableUserPreferenceAccess %v", s.Name, len(s.Policy), len(s.Configuration), s.Policy["EnableUserPreferenceAccess"])
		}
		if _, pin := s.Configuration["ProfilePin"]; pin {
			t.Errorf("%s's PIN is among its settings", s.Name)
		}
	}
}

// An account is never made without a password, and one made with one is listed, and gone once deleted.
func TestAnAccountMadeAndDeleted(t *testing.T) {
	ctx := server(t)

	if got, _, err := client.CreateUser(ctx, "neutral-nobody", ""); !errors.Is(err, embyfin.ErrNoPassword) {
		t.Errorf("an account with no password = %+v, %v; want it refused", got, err)
	}

	made, left, err := client.CreateUser(ctx, "neutral-guest", sdkacc.Password())
	if err != nil {
		t.Fatal(err)
	}
	deleted := false
	later(t, "deleting the account", func(ctx context.Context) error {
		if deleted {
			return nil
		}

		return client.DeleteUser(ctx, made.ID)
	})
	if left.Unchecked != "" {
		t.Errorf("the new account could not be checked for another's watch state: %s", left.Unchecked)
	}
	if got := accounts(t); !slices.Contains(got, made.ID) {
		t.Errorf("the accounts after one was made = %v, want %s among them", got, made.ID)
	}

	if err := client.DeleteUser(ctx, made.ID); err != nil {
		t.Fatal(err)
	}
	deleted = true
	if got := accounts(t); slices.Contains(got, made.ID) {
		t.Errorf("the accounts after it was deleted = %v", got)
	}
}

// An account told it may see one library sees what is in it and not what is in another, and sees both again when told it may see every one.
// The servers name a library differently in an account's settings, and neither keeps what is hidden out of every read by itself.
func TestWhatAnAccountMaySee(t *testing.T) {
	ctx := server(t)
	alien := film(t, sdkacc.Alien)
	show := series(t, sdkacc.Severance)
	later(t, "letting the account see every library again", func(ctx context.Context) error {
		_, _, err := client.SetUserLibraries(ctx, aliceID, true, nil)

		return err
	})

	sees := func(itemID string) bool {
		t.Helper()

		_, visible, err := client.VisibleUserItem(ctx, aliceID, itemID)
		if err != nil {
			t.Fatal(err)
		}

		return visible
	}

	if _, _, err := client.SetUserLibraries(ctx, aliceID, false, []embyfin.VirtualFolder{*library(t, filmLibrary)}); err != nil {
		t.Fatal(err)
	}
	if !sees(alien.ID) {
		t.Error("the account cannot see a film of the one library it may see")
	}
	if sees(show.ID) {
		t.Error("the account can see a series of a library it may not see")
	}

	if _, _, err := client.SetUserLibraries(ctx, aliceID, true, nil); err != nil {
		t.Fatal(err)
	}
	if !sees(alien.ID) || !sees(show.ID) {
		t.Errorf("the account allowed every library sees the film: %v, the series: %v", sees(alien.ID), sees(show.ID))
	}

	if got, visible, err := client.VisibleUserItem(ctx, aliceID, "999999999"); err == nil {
		t.Errorf("an id no item has was read for the account: %+v, visible %v", got, visible)
	}
}
