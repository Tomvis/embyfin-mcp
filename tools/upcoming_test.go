package tools

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// show_upcoming lists the episodes still to air as the server orders them, with the date cut to the day and the count of them all.
func TestShowUpcoming(t *testing.T) {
	t.Parallel()

	s := newFakeServer(t)
	s.jellyfin = true
	s.mux.HandleFunc("GET /Users", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, []map[string]any{{"Id": "u1", "Name": "root", "Policy": map[string]any{"IsAdministrator": true}}})
	})
	s.mux.HandleFunc("GET /Shows/Upcoming", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"TotalRecordCount": 7, "Items": []map[string]any{
			{"Id": "e1", "Name": "Yet To Air", "Type": "Episode", "SeriesName": "Show", "ParentIndexNumber": 2, "IndexNumber": 3, "PremiereDate": "2099-03-04T00:00:00.0000000Z", "Path": "/media/shows/Show/Season 02/Show S02E03.mkv"},
			{"Id": "e2", "Name": "Later", "Type": "Episode", "SeriesName": "Show"},
		}})
	})
	cs := session(t, s, Options{})

	out := mustCall(t, cs, "show_upcoming", map[string]any{"limit": 2, "offset": 4})
	rows, ok := out["episodes"].([]any)
	if !ok || len(rows) != 2 || out["total"] != float64(7) || out["user"] != "root" {
		t.Fatalf("show_upcoming = %v", out)
	}
	if first, ok := rows[0].(map[string]any); !ok || first["airs"] != "2099-03-04" || first["season"] != float64(2) || first["episode"] != float64(3) || first["series"] != "Show" || first["path"] == nil {
		t.Errorf("the first row = %v", rows[0])
	}
	if asked := s.requests("/Shows/Upcoming"); len(asked) != 1 || !strings.Contains(asked[0].Query, "userId=u1") || !strings.Contains(asked[0].Query, "limit=2") || !strings.Contains(asked[0].Query, "startIndex=4") {
		t.Errorf("the server was asked %v", asked)
	}
}

// collection_get lists what a collection is missing only when asked, says why a collection made by hand has nothing to be compared with, and is
// refused on Jellyfin, which has no call for it.
func TestCollectionGetMissing(t *testing.T) {
	t.Parallel()

	serve := func(s *fakeServer, ids map[string]string) {
		s.mux.HandleFunc("GET /Items", func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(r.URL.Query().Get("IncludeItemTypes")+r.URL.Query().Get("includeItemTypes"), "BoxSet") || r.URL.Query().Get("Ids")+r.URL.Query().Get("ids") == "c1" {
				writeJSON(t, w, map[string]any{"Items": []map[string]any{{"Id": "c1", "Name": "Alien Collection", "Type": "BoxSet", "ProviderIds": ids}}, "TotalRecordCount": 1})
				return
			}
			writeJSON(t, w, map[string]any{"Items": []map[string]any{{"Id": "m1", "Name": "Alien", "Type": "Movie"}}, "TotalRecordCount": 1})
		})
	}

	s := newFakeServer(t)
	serve(s, map[string]string{"Tmdb": "8091"})
	s.mux.HandleFunc("GET /Collections/c1/Missing", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{{"Name": "Alien³", "ProductionYear": 1992, "ProviderIds": map[string]string{"Tmdb": "8077"}}}, "TotalRecordCount": 1})
	})
	cs := session(t, s, Options{})
	if out := mustCall(t, cs, "collection_get", map[string]any{"collection": "c1"}); out["missing"] != nil || len(s.requests("/Collections/c1/Missing")) != 0 {
		t.Errorf("collection_get without missing = %v, and it asked for what is missing", out)
	}
	out := mustCall(t, cs, "collection_get", map[string]any{"collection": "c1", "missing": true})
	missing, ok := out["missing"].([]any)
	if !ok || len(missing) != 1 || out["missing_note"] != nil {
		t.Fatalf("collection_get with missing = %v", out)
	}
	if film, ok := missing[0].(map[string]any); !ok || film["name"] != "Alien³" || film["year"] != float64(1992) {
		t.Errorf("the missing film = %v", missing[0])
	}

	// made by hand: nothing to compare with, and said
	hand := newFakeServer(t)
	serve(hand, nil)
	hand.mux.HandleFunc("GET /Collections/c1/Missing", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{}, "TotalRecordCount": 0})
	})
	if out := mustCall(t, session(t, hand, Options{}), "collection_get", map[string]any{"collection": "c1", "missing": true}); out["missing"] != nil || !strings.Contains(fmt.Sprint(out["missing_note"]), "no TMDB id") {
		t.Errorf("collection_get with missing, of a collection made by hand = %v", out)
	}

	jf := newFakeServer(t)
	jf.jellyfin = true
	if msg := mustRefuse(t, session(t, jf, Options{}), "collection_get", map[string]any{"collection": "c1", "missing": true}); !strings.Contains(msg, "on Emby alone") {
		t.Errorf("collection_get with missing on Jellyfin = %q", msg)
	}
}
