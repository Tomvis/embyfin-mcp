//go:build acceptance

package tools_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/go-kt/test/env"

	"github.com/katbyte/embyfin-mcp/lib/testenv"
)

// show_upcoming lists the episodes dated in the future. An episode written with an air date of 2099 is one on Jellyfin, file and all (12.4); Emby
// does not list an episode it holds a file for, whatever its date (4.10), which the tool says and this holds it to.
func TestAnEpisodeYetToAir(t *testing.T) {
	if testenv.DataDir() == "" {
		t.Skip("EMBYFIN_TEST_DATA is not set")
	}
	const show, title = "Star Trek The Next Generation", "Zzyzx Yet To Air"
	tng := findItem(t, "Messy Shows", "Series", show)
	file := filepath.Join(testenv.DataDir(), "messy-shows", show, "Season 01", show+" S01E09.mp4")
	nfo := strings.TrimSuffix(file, ".mp4") + ".nfo"
	t.Cleanup(func() {
		_ = os.Remove(file)
		_ = os.Remove(nfo)
		scanUntilTrue(t, "Messy Shows", func() bool { there, _ := held(t, tng, 1, 9); return !there })
	})
	env.WriteFile(t, file, fixtureVideo(t, "messy-shows", show, "Season 01", show+" S01E01.mp4"))
	env.WriteFile(t, nfo, []byte("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<episodedetails>\n  <title>"+title+"</title>\n  <season>1</season>\n  <episode>9</episode>\n  <aired>2099-03-04</aired>\n</episodedetails>\n"))
	scanUntilTrue(t, "Messy Shows", func() bool { there, _ := held(t, tng, 1, 9); return there })

	out := suite.Call(t, "show_upcoming", nil)
	var row map[string]any
	for _, e := range acctest.Rows(t, out["episodes"], "episodes") {
		if acctest.Str(e["name"]) == title {
			row = e
		}
	}
	if !isJellyfin() {
		if row != nil {
			t.Errorf("Emby lists an episode it holds a file for as upcoming: %v. show_upcoming says it does not", row)
		}

		return
	}
	if row == nil || acctest.Str(row["airs"]) != "2099-03-04" || acctest.Str(row["series"]) != show || acctest.Num(t, row["season"], "season") != 1 || acctest.Num(t, row["episode"], "episode") != 9 || !strings.HasSuffix(acctest.Str(row["path"]), " S01E09.mp4") || acctest.Num(t, out["total"], "total") < 1 {
		t.Errorf("show_upcoming = %v, want the episode dated 2099 with its file", out)
	}
	// one row a page: the limit holds and the total still counts them all
	if page := suite.Call(t, "show_upcoming", map[string]any{"limit": 1}); len(acctest.RowsOf(page["episodes"])) != 1 || acctest.Num(t, page["total"], "total") != acctest.Num(t, out["total"], "total") {
		t.Errorf("show_upcoming with limit 1 = %v", page)
	}
}

// collection_get with missing lists the films TMDB puts in a collection that the server holds none of, on Emby: a collection of Alien and Aliens
// given the Alien collection's TMDB id lacks the later films. A collection made by hand carries no such id, which the answer says, and Jellyfin has
// no call for any of it.
func TestWhatACollectionIsMissing(t *testing.T) {
	alien, aliens := findItem(t, "Movies", "Movie", "Alien"), findItem(t, "Movies", "Movie", "Aliens")
	// a name the provider cassettes know: Jellyfin looks a new collection's name up at TMDB
	made := suite.Call(t, "collection_create", map[string]any{"name": "Zzyzx Edges", "item_ids": []any{alien, aliens}})
	id := acctest.Str(made["id"])
	deleteLater(t, "collection_delete", "collection", id)

	if isJellyfin() {
		if msg := suite.CallErr(t, "collection_get", map[string]any{"collection": id, "missing": true}); !strings.Contains(msg, "on Emby alone") {
			t.Errorf("collection_get with missing on Jellyfin = %q", msg)
		}

		return
	}

	byHand := suite.Call(t, "collection_get", map[string]any{"collection": id, "missing": true})
	if byHand["missing"] != nil || !strings.Contains(acctest.Str(byHand["missing_note"]), "no TMDB id") || len(acctest.RowsOf(byHand["items"])) != 2 {
		t.Fatalf("collection_get with missing, of a collection made by hand = %v", byHand)
	}

	// Emby asks TMDB for the collection in its own words, which only a recording answers: until one is made the rest is skipped, not failed as a miss
	const lookup = "api.themoviedb.org/3/collection/8091?"
	if cassette, err := os.ReadFile(filepath.Join("testdata", "cassettes", "emby", "api.themoviedb.org.json")); !testenv.Recording() && (err != nil || !strings.Contains(string(cassette), lookup)) {
		t.Skipf("no recording of %s: record it with EMBYFIN_TEST_RECORD=1", lookup)
	}

	// the Alien collection's id on TMDB, given the way the server's own editor gives it: the whole item sent back with the id added
	admin := os.Getenv("EMBYFIN_TEST_ADMIN_ID")
	status, raw := apiAs(t, http.MethodGet, "/Users/"+admin+"/Items/"+id, "", "", nil)
	var whole map[string]any
	if err := json.Unmarshal(raw, &whole); err != nil || status != http.StatusOK {
		t.Fatalf("reading the collection: HTTP %d: %s", status, raw)
	}
	whole["ProviderIds"] = map[string]string{"Tmdb": "8091"}
	if status, raw := apiAs(t, http.MethodPost, "/Items/"+id, "", "", whole); status/100 != 2 {
		t.Fatalf("giving the collection its TMDB id: HTTP %d: %s", status, raw)
	}

	out := suite.Call(t, "collection_get", map[string]any{"collection": id, "missing": true})
	missing := acctest.Rows(t, out["missing"], "missing")
	if len(missing) == 0 || out["missing_note"] != nil {
		t.Fatalf("collection_get with missing = %v, want the Alien films the server does not hold", out)
	}
	for _, film := range missing {
		tmdb := acctest.Str(acctest.Object(t, film["metadata_provider_ids"], "metadata_provider_ids")["tmdb"])
		if tmdb == "" || tmdb == "348" || tmdb == "679" || acctest.Str(film["name"]) == "" {
			t.Errorf("a missing film = %v, want one with a TMDB id that is neither Alien's nor Aliens'", film)
		}
	}
}
