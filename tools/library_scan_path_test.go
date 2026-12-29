package tools

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// library_scan with a path tells the server that one place changed, and only for a path inside a library's folder: both servers answer yes for any
// other and read nothing.
func TestLibraryScanPath(t *testing.T) {
	t.Parallel()

	s := newFakeServer(t)
	var sent []string
	s.mux.HandleFunc("GET /Library/VirtualFolders/Query", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{
			{"Name": "Movies", "ItemId": "3", "CollectionType": "movies", "Locations": []string{"/media/movies"}},
			{"Name": "Shows", "ItemId": "5", "CollectionType": "tvshows", "Locations": []string{"/media/shows", "/more/shows"}},
		}})
	})
	s.mux.HandleFunc("GET /System/Configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"LibraryMonitorDelaySeconds": 90})
	})
	s.mux.HandleFunc("POST /Library/Media/Updated", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sent = append(sent, string(raw))
		w.WriteHeader(http.StatusNoContent)
	})
	cs := session(t, s, Options{EnableWrite: true})

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"path": "/media/moviesque/Film (2000)"}, "is in no library's folder"},
		{map[string]any{"path": "/elsewhere"}, "the libraries hold /media/movies, /media/shows, /more/shows"},
		{map[string]any{"path": "/more/shows/Show", "library": "Movies"}, "is in the library Shows, not Movies"},
	} {
		if msg := mustRefuse(t, cs, "library_scan", tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("library_scan %v = %q, want %q in it", tc.args, msg, tc.want)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("a refused library_scan told the server %q", sent)
	}

	out := mustCall(t, cs, "library_scan", map[string]any{"path": " /more/shows/Show/Season 01 ", "library": "shows"})
	if out["library"] != "Shows" || out["path"] != "/more/shows/Show/Season 01" || out["delay_s"] != float64(90) || !boolean(t, out["started"], "started") {
		t.Errorf("library_scan with a path = %v", out)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], `"Path":"/more/shows/Show/Season 01"`) {
		t.Errorf("the server was told %q", sent)
	}
	if len(s.requests("/Library/Refresh")) != 0 {
		t.Error("library_scan with a path also started a scan of every library")
	}
}
