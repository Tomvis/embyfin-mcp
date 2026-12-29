//go:build acceptance

package tools_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// item_versions_merge shows two copies of a film, held in two libraries, as one film in two versions, and item_versions_split sets them apart again.
// Only films that can be one film are merged: both servers answer yes to a film and an episode, and Jellyfin then folds the episode into the film
// (12.4), so that is refused before anything is sent.
func TestTwoCopiesOfAFilmAreMergedAndSplit(t *testing.T) {
	first, second := findItem(t, "Movies", "Movie", "Arrival"), findItem(t, "Messy Movies", "Movie", "Arrival")
	// apart again however the test ends; a split of films already apart is refused, which is fine here
	t.Cleanup(func() { _, _ = suite.Invoke("item_versions_split", map[string]any{"id": first}) })
	ids := func(rows any) []string {
		versions := acctest.RowsOf(rows)
		out := make([]string, 0, len(versions))
		for _, v := range versions {
			out = append(out, acctest.Str(v["id"]))
		}

		return acctest.Sorted(out)
	}
	both := acctest.Sorted([]string{first, second})

	if msg := suite.CallErr(t, "item_versions_merge", map[string]any{"ids": []any{first}}); !strings.Contains(msg, "two films or more") {
		t.Errorf("merging one film = %q", msg)
	}
	if msg := suite.CallErr(t, "item_versions_merge", map[string]any{"ids": []any{first, findItem(t, "Movies", "Movie", "Aliens")}}); !strings.Contains(msg, "different films by their") {
		t.Errorf("merging two different films = %q", msg)
	}
	episode := acctest.Str(acctest.Rows(t, suite.Call(t, "library_items", map[string]any{"library": "Shows", "types": "Episode", "limit": 1})["items"], "items")[0]["id"])
	if msg := suite.CallErr(t, "item_versions_merge", map[string]any{"ids": []any{first, episode}}); !strings.Contains(msg, "only films are merged here") {
		t.Errorf("merging a film and an episode = %q", msg)
	}
	if msg := suite.CallErr(t, "item_versions_split", map[string]any{"id": first}); !strings.Contains(msg, "held in one file") {
		t.Errorf("splitting a film held in one file = %q", msg)
	}

	merged := suite.Call(t, "item_versions_merge", map[string]any{"ids": []any{first, second}})
	if got := ids(merged["versions"]); !slices.Equal(got, both) {
		t.Fatalf("item_versions_merge = %v, want the versions %v", merged, both)
	}
	// each library still lists its copy under the id it had, on both servers: it is a search of the whole server that lists the film once
	if findItem(t, "Movies", "Movie", "Arrival") != first || findItem(t, "Messy Movies", "Movie", "Arrival") != second {
		t.Error("a library no longer lists its copy of the merged film under the id it had: item_versions_merge says each still does")
	}
	// merged again, nothing more changes
	if again := suite.Call(t, "item_versions_merge", map[string]any{"ids": []any{second, first}}); !slices.Equal(ids(again["versions"]), both) {
		t.Errorf("item_versions_merge a second time = %v", again)
	}

	// split by the id of either: here the one given second
	split := suite.Call(t, "item_versions_split", map[string]any{"id": second})
	if got := ids(split["was"]); !slices.Equal(got, both) || split["still_together"] != nil {
		t.Errorf("item_versions_split = %v, want was %v and nothing still together", split, both)
	}
	if findItem(t, "Movies", "Movie", "Arrival") != first || findItem(t, "Messy Movies", "Movie", "Arrival") != second {
		t.Error("the two films are not each in their library again under the ids they had")
	}
}

// Jellyfin holds the files of one film in one folder as one whatever is asked: it answers a split with yes and changes nothing (12.4), which
// item_versions_split says and does not pass off as done. Emby splits those too, and a scan does not put them back, so it is not tried here: the
// other tests read that film as one.
func TestJellyfinKeepsAFoldersVersionsTogether(t *testing.T) {
	if !isJellyfin() {
		t.Skip("Emby splits files that share a folder")
	}

	msg := suite.CallErr(t, "item_versions_split", map[string]any{"id": findItem(t, "Messy Movies", "Movie", "Blade Runner")})
	if !strings.Contains(msg, "nothing was changed") || !strings.Contains(msg, "in 2 files") {
		t.Errorf("splitting two files in one folder on Jellyfin = %q", msg)
	}
}
