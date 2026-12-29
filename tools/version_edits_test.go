package tools

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// versionServer is a canned Jellyfin holding three films and an episode, which keeps what was merged: an item read names every file it is held in, as
// Jellyfin answers it.
type versionServer struct {
	*fakeServer

	mu     sync.Mutex
	groups [][]string
	stuck  bool // answers yes to a split and changes nothing, as Jellyfin does for files that share a folder
}

func newVersionServer(t *testing.T) *versionServer {
	t.Helper()

	s := &versionServer{fakeServer: newFakeServer(t)}
	s.jellyfin = true
	paths := map[string]string{"a1": "/media/movies/Arrival (2016)/Arrival (2016).mp4", "a2": "/media/4k/Arrival (2016)/Arrival (2016).mp4", "d1": "/media/movies/Dune (2021)/Dune (2021).mp4", "e1": "/media/shows/Show/Season 01/Show S01E01.mp4"}
	items := map[string]map[string]any{
		"a1": {"Id": "a1", "Name": "Arrival", "Type": "Movie", "Path": paths["a1"], "ProviderIds": map[string]string{"Tmdb": "329865"}},
		"a2": {"Id": "a2", "Name": "Arrival", "Type": "Movie", "Path": paths["a2"], "ProviderIds": map[string]string{"Tmdb": "329865", "Imdb": "tt2543164"}},
		"d1": {"Id": "d1", "Name": "Dune", "Type": "Movie", "Path": paths["d1"], "ProviderIds": map[string]string{"Tmdb": "438631"}},
		"e1": {"Id": "e1", "Name": "Pilot", "Type": "Episode", "Path": paths["e1"]},
	}
	held := func(id string) []string {
		for _, g := range s.groups {
			if slices.Contains(g, id) {
				return append([]string{id}, slices.DeleteFunc(slices.Clone(g), func(o string) bool { return o == id })...)
			}
		}

		return []string{id}
	}

	s.mux.HandleFunc("GET /Items", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		found := []map[string]any{}
		if id := r.URL.Query().Get("ids"); items[id] != nil {
			together := held(id)
			sources := make([]map[string]any, 0, len(together))
			for _, v := range together {
				sources = append(sources, map[string]any{"Id": v, "Path": paths[v], "Container": "mp4"})
			}
			row := maps.Clone(items[id])
			row["MediaSources"] = sources
			found = append(found, row)
		}
		writeJSON(t, w, map[string]any{"Items": found, "TotalRecordCount": len(found)})
	})
	// an id no item query finds is looked for as a version in the first administrator's view
	s.mux.HandleFunc("GET /Users", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, []map[string]any{{"Id": "u1", "Name": "root", "Policy": map[string]any{"IsAdministrator": true}}})
	})
	s.mux.HandleFunc("GET /Items/{id}", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "Item not found", http.StatusNotFound) })
	s.mux.HandleFunc("POST /Videos/MergeVersions", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.groups = append(s.groups, r.URL.Query()["ids"])
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("DELETE /Videos/{id}/AlternateSources", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if !s.stuck {
			s.groups = slices.DeleteFunc(s.groups, func(g []string) bool { return slices.Contains(g, r.PathValue("id")) })
		}
		w.WriteHeader(http.StatusNoContent)
	})

	return s
}

// item_versions_merge merges only films that can be one film, and item_versions_split says so when the server answers yes and changes nothing.
func TestVersionsMergeAndSplit(t *testing.T) {
	t.Parallel()

	s := newVersionServer(t)
	cs := session(t, s.fakeServer, Options{EnableWrite: true})

	for _, tc := range []struct {
		ids  []any
		want string
	}{
		{[]any{"a1"}, "two films or more"},
		{[]any{"a1", " a1 "}, "two films or more"},
		{[]any{"a1", "zz"}, "no item with id zz"},
		{[]any{"a1", "e1"}, "only films are merged here"},
		{[]any{"a1", "a2", "d1"}, "different films by their tmdb ids, 329865 and 438631"},
	} {
		if msg := mustRefuse(t, cs, "item_versions_merge", map[string]any{"ids": tc.ids}); !strings.Contains(msg, tc.want) {
			t.Errorf("item_versions_merge %v = %q, want %q in it", tc.ids, msg, tc.want)
		}
	}
	if sent := len(s.requests("/Videos/MergeVersions")); sent != 0 {
		t.Fatalf("a refused merge was sent %d times", sent)
	}
	if msg := mustRefuse(t, cs, "item_versions_split", map[string]any{"id": "a1"}); !strings.Contains(msg, "held in one file") {
		t.Errorf("splitting a film in one file = %q", msg)
	}

	out := mustCall(t, cs, "item_versions_merge", map[string]any{"ids": []any{"a1", "a2"}})
	versions, ok := out["versions"].([]any)
	if !ok || len(versions) != 2 || out["name"] != "Arrival" {
		t.Fatalf("item_versions_merge = %v", out)
	}
	if sent := s.requests("/Videos/MergeVersions"); len(sent) != 1 || sent[0].Query != "ids=a1&ids=a2" {
		t.Errorf("the merge sent = %v", sent)
	}

	// the server answers yes and keeps them together: said, and not as a split
	s.stuck = true
	if msg := mustRefuse(t, cs, "item_versions_split", map[string]any{"id": "a2"}); !strings.Contains(msg, "nothing was changed") {
		t.Errorf("a split the server did not do = %q", msg)
	}
	s.stuck = false

	out = mustCall(t, cs, "item_versions_split", map[string]any{"id": "a2"})
	if was, ok := out["was"].([]any); !ok || len(was) != 2 || out["still_together"] != nil {
		t.Errorf("item_versions_split = %v", out)
	}
	if msg := mustRefuse(t, cs, "item_versions_split", map[string]any{"id": "a1"}); !strings.Contains(msg, "held in one file") {
		t.Errorf("a1 after the split = %q", msg)
	}
}
