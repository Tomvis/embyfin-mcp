//go:build acceptance

package tools_test

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	jfclient "github.com/katbyte/embyfin-mcp/sdk/jf/12.1.0/client"
	"github.com/katbyte/embyfin-mcp/sdk/jf/12.1.0/jf"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// What user_delete says of what goes with an account and what stays: its playlist is still there afterwards, belonging to nobody, and an account made
// again by the same name is a new one, with a new id and none of the old one's marks.
//
// Jellyfin lists the new one with the old one's marks all the same (12.2), which user_create clears and says it did; Emby hands a new account
// nothing. The day Jellyfin stops, its note is no longer there and this fails, which is when the clearing can go.
func TestADeletedAccountsPlaylistStaysAndItsMarksGo(t *testing.T) {
	password := os.Getenv("EMBYFIN_TEST_PASSWORD")
	if password == "" {
		t.Skip("EMBYFIN_TEST_PASSWORD is not set")
	}
	const account, list = "zzyzxgone", "Zzyzx Left Behind"
	arrival := findItem(t, "Movies", "Movie", "Arrival")
	t.Cleanup(func() {
		for _, u := range acctest.Rows(t, suite.Call(t, "user_list", nil)["users"], "users") {
			if acctest.Str(u["name"]) == account {
				suite.Call(t, "user_delete", map[string]any{"user": account, "confirm": true})
			}
		}
		for _, p := range acctest.RowsOf(suite.Call(t, "playlist_list", nil)["playlists"]) {
			if acctest.Str(p["name"]) == list {
				suite.Call(t, "playlist_delete", map[string]any{"playlist": acctest.Str(p["id"]), "confirm": true})
			}
		}
	})

	first := acctest.Str(suite.Call(t, "user_create", map[string]any{"name": account, "password": password, "libraries": []any{"Movies"}})["id"])
	playlist := acctest.Str(suite.Call(t, "playlist_create", map[string]any{"name": list, "user": account, "item_ids": []any{arrival}})["id"])
	suite.Call(t, "item_set_state", map[string]any{"id": arrival, "user": account, "watched": true, "favourite": true})
	// a like as well, which no tool gives, so that the clearing on Jellyfin takes a rating off too
	if isJellyfin() {
		jfc, err := jfclient.New(os.Getenv("EMBYFIN_SERVER"), os.Getenv("EMBYFIN_TOKEN"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := jfc.UserData.UpdateUserItemRating(ctx, jf.ItemID(arrival), jf.UpdateUserItemRatingOptions{UserId: jf.UserID(first), Likes: new(true)}); err != nil {
			t.Fatal(err)
		}
	}
	if stats := suite.Call(t, "user_stats", map[string]any{"user": account}); acctest.Num(t, stats["movies_watched"], "movies_watched") != 1 || acctest.Num(t, stats["favourites"], "favourites") != 1 {
		t.Fatalf("user_stats before the delete = %v, want one film watched and favourited", stats)
	}

	gone := suite.Call(t, "user_delete", map[string]any{"user": account, "confirm": true})
	if acctest.Str(gone["id"]) != first || !strings.Contains(acctest.Str(gone["note"]), "playlists are not removed") {
		t.Errorf("user_delete = %v", gone)
	}
	if msg := suite.CallErr(t, "user_get", map[string]any{"user": account}); !strings.Contains(msg, "no user named") {
		t.Errorf("user_get after the delete = %q", msg)
	}
	if canLogIn(t, account, password) {
		t.Error("the deleted account still logs in")
	}

	// its playlist is still listed, and still holds the film
	rows := acctest.RowsOf(suite.Call(t, "playlist_list", nil)["playlists"])
	listed := make([]string, 0, len(rows))
	for _, p := range rows {
		listed = append(listed, acctest.Str(p["id"]))
	}
	if !slices.Contains(listed, playlist) {
		t.Errorf("the deleted account's playlist %s is not among %v: user_delete says it stays", playlist, listed)
	} else if got := playlistNames(t, playlist, ""); !slices.Equal(got, []string{"Arrival"}) {
		t.Errorf("the playlist left behind holds %v, want Arrival", got)
	}

	// the name again is another account, with nothing of the first one's
	second := suite.Call(t, "user_create", map[string]any{"name": account, "password": password})
	if acctest.Str(second["id"]) == first || acctest.Str(second["id"]) == "" || !acctest.BoolOf(second["all_libraries"]) {
		t.Errorf("the account made again = %v, want a new id (the first was %s) and every library", second, first)
	}
	if note, cleared := acctest.Str(second["note"]), "listed with such state on 1 of the items it sees, each cleared again"; strings.Contains(note, cleared) != isJellyfin() || strings.Contains(note, "could not be cleared") {
		t.Errorf("user_create's note for the account made again = %q: on Jellyfin it says the one film it was listed with was cleared (%q), and on Emby nothing of the kind", note, cleared)
	}
	if stats := suite.Call(t, "user_stats", map[string]any{"user": account}); acctest.Num(t, stats["movies_watched"], "movies_watched") != 0 || acctest.Num(t, stats["favourites"], "favourites") != 0 {
		t.Errorf("user_stats of the account made again = %v, want nothing watched or favourited", stats)
	}
}

// user_edit changes what an account may do, and the server acts on it: an account switched off is refused at sign-in and what it was signed in with
// stops working, and switched on again it signs in. Both servers refuse to switch an administrator off (seen on Emby 4.10 and Jellyfin 12.4), which
// user_edit says before it sends anything.
func TestAnAccountSwitchedOffCannotSignIn(t *testing.T) {
	password := os.Getenv("EMBYFIN_TEST_PASSWORD")
	if password == "" {
		t.Skip("EMBYFIN_TEST_PASSWORD is not set")
	}
	const account = "zzyzxoff"
	t.Cleanup(func() {
		for _, u := range acctest.Rows(t, suite.Call(t, "user_list", nil)["users"], "users") {
			if acctest.Str(u["name"]) == account {
				suite.Call(t, "user_edit", map[string]any{"user": account, "admin": false})
				suite.Call(t, "user_delete", map[string]any{"user": account, "confirm": true})
			}
		}
	})
	signsIn := func() int {
		status, _ := apiAs(t, http.MethodPost, "/Users/AuthenticateByName", "", "", map[string]string{"Username": account, "Pw": password})

		return status
	}

	made := suite.Call(t, "user_create", map[string]any{"name": account, "password": password})
	if acctest.BoolOf(made["disabled"]) || !acctest.BoolOf(made["downloads"]) || !acctest.BoolOf(made["transcoding"]) || acctest.Num(t, made["stream_limit"], "stream_limit") != 0 {
		t.Fatalf("a new account = %v, want one switched on that may download and transcode, with no stream limit", made)
	}
	token := signIn(t, account, password, "zzyzxoff-device")

	off := suite.Call(t, "user_edit", map[string]any{"user": account, "disabled": true})
	if was := acctest.Object(t, off["was"], "was"); !acctest.BoolOf(off["disabled"]) || acctest.BoolOf(was["disabled"]) {
		t.Fatalf("user_edit disabled = %v", off)
	}
	if status := signsIn(); status != http.StatusForbidden {
		t.Errorf("signing in to an account switched off answered HTTP %d, want 403", status)
	}
	if status, _ := apiAs(t, http.MethodGet, "/Users/"+acctest.Str(made["id"]), token, "zzyzxoff-device", nil); status != http.StatusUnauthorized {
		t.Errorf("the token of an account switched off answered HTTP %d, want 401", status)
	}

	// the rating is named as the server names it and comes back as that server's score for it: 7 on Emby, 13 on Jellyfin
	score := 7
	if isJellyfin() {
		score = 13
	}
	on := suite.Call(t, "user_edit", map[string]any{"user": account, "disabled": false, "remote_access": false, "downloads": false, "transcoding": false, "stream_limit": 2, "max_rating": "PG-13"})
	if acctest.BoolOf(on["disabled"]) || acctest.BoolOf(on["remote_access"]) || acctest.BoolOf(on["downloads"]) || acctest.BoolOf(on["transcoding"]) || acctest.Num(t, on["stream_limit"], "stream_limit") != 2 || acctest.Num(t, on["max_rating_score"], "max_rating_score") != score {
		t.Errorf("user_edit with several permissions = %v", on)
	}
	if status := signsIn(); status != http.StatusOK {
		t.Errorf("signing in to an account switched back on answered HTTP %d", status)
	}
	if lifted := suite.Call(t, "user_edit", map[string]any{"user": account, "max_rating": "none", "stream_limit": 0}); lifted["max_rating_score"] != nil || acctest.Num(t, lifted["stream_limit"], "stream_limit") != 0 {
		t.Errorf("user_edit lifting the limits = %v", lifted)
	}
	if msg := suite.CallErr(t, "user_edit", map[string]any{"user": account, "max_rating": "ZZ-99"}); !strings.Contains(msg, "no rating named") {
		t.Errorf("a rating the server has not = %q", msg)
	}

	// an administrator: made only with confirm_admin, and not switched off while it is one
	if msg := suite.CallErr(t, "user_edit", map[string]any{"user": account, "admin": true}); !strings.Contains(msg, "confirm_admin=true") {
		t.Errorf("making an administrator without confirm_admin = %q", msg)
	}
	if admin := suite.Call(t, "user_edit", map[string]any{"user": account, "admin": true, "confirm_admin": true}); !acctest.BoolOf(admin["admin"]) {
		t.Errorf("user_edit admin = %v", admin)
	}
	if msg := suite.CallErr(t, "user_edit", map[string]any{"user": account, "disabled": true}); !strings.Contains(msg, "take that away first") {
		t.Errorf("switching an administrator off = %q", msg)
	}
	// the server's own refusal, which the tool's guard stands in front of: the day a server allows it, the guard can go
	if status, raw := apiAs(t, http.MethodPost, "/Users/"+acctest.Str(made["id"])+"/Policy", "", "", map[string]any{"IsAdministrator": true, "IsDisabled": true}); status/100 == 2 {
		t.Errorf("the server let an administrator be switched off (HTTP %d: %s): user_edit need not refuse it any more", status, raw)
	}
	if both := suite.Call(t, "user_edit", map[string]any{"user": account, "admin": false, "disabled": true}); acctest.BoolOf(both["admin"]) || !acctest.BoolOf(both["disabled"]) {
		t.Errorf("unmaking an administrator and switching it off = %v", both)
	}
}
