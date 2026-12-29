package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// liveTVServer is a canned server with two channels, three showings and the timers it is sent.
type liveTVServer struct {
	*fakeServer

	mu     sync.Mutex
	timers []map[string]any
	series []map[string]any
	// deaf makes it answer yes to a timer and keep none
	deaf bool
}

func newLiveTVServer(t *testing.T, jellyfin bool) *liveTVServer {
	t.Helper()

	s := &liveTVServer{fakeServer: newFakeServer(t)}
	s.jellyfin = jellyfin
	s.mux.HandleFunc("GET /Users", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, []map[string]any{{"Id": "u1", "Name": "root", "Policy": map[string]any{"IsAdministrator": true, "EnableAllFolders": true, "EnableAllChannels": true}}})
	})
	s.mux.HandleFunc("GET /Users/Query", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{{"Id": "u1", "Name": "root", "Policy": map[string]any{"IsAdministrator": true, "EnableAllFolders": true, "EnableAllChannels": true}}}, "TotalRecordCount": 1})
	})
	s.mux.HandleFunc("GET /Library/VirtualFolders/Query", func(w http.ResponseWriter, _ *http.Request) { writeJSON(t, w, page()) })
	s.mux.HandleFunc("GET /Library/VirtualFolders", func(w http.ResponseWriter, _ *http.Request) { writeJSON(t, w, []any{}) })
	s.mux.HandleFunc("GET /LiveTv/Channels", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{
			{"Id": "c1", "Name": "Zzyzx One", "Number": "101", "CurrentProgram": map[string]any{"Id": "p1", "Name": "News", "StartDate": "2026-01-01T10:00:00.0000000Z", "EndDate": "2026-01-01T11:00:00.0000000Z"}},
			{"Id": "c2", "Name": "Zzyzx Two", "ChannelNumber": "102"},
		}, "TotalRecordCount": 2})
	})
	s.mux.HandleFunc("GET /LiveTv/Programs", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{
			{"Id": "p1", "Name": "News", "ChannelId": "c1", "ChannelName": "Zzyzx One", "StartDate": "2026-01-01T10:00:00.0000000Z", "EndDate": "2026-01-01T11:00:00.0000000Z"},
			{"Id": "p2", "Name": "Show", "EpisodeTitle": "Part 2", "ParentIndexNumber": 1, "IndexNumber": 2, "IsSeries": true, "ChannelId": "c2", "ChannelName": "Zzyzx Two", "StartDate": "2026-01-01T11:00:00.0000000Z", "EndDate": "2026-01-01T12:00:00.0000000Z", "TimerId": "t9"},
		}, "TotalRecordCount": 7})
	})
	list := func(of *[]map[string]any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			writeJSON(t, w, map[string]any{"Items": *of, "TotalRecordCount": len(*of)})
		}
	}
	s.mux.HandleFunc("GET /LiveTv/Timers", list(&s.timers))
	s.mux.HandleFunc("GET /LiveTv/SeriesTimers", list(&s.series))
	s.mux.HandleFunc("GET /LiveTv/Recordings", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{{"Id": "r1", "Name": "Show", "EpisodeTitle": "Part 1", "ChannelName": "Zzyzx Two", "Status": "Completed", "Path": "/recordings/Show/Part 1.ts"}}, "TotalRecordCount": 1})
	})
	s.mux.HandleFunc("GET /LiveTv/Timers/Defaults", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("ProgramId")
		if id != "p1" && id != "p2" {
			http.Error(w, "Error processing request.", http.StatusInternalServerError)
			return
		}
		writeJSON(t, w, map[string]any{"ProgramId": id, "Name": map[string]string{"p1": "News", "p2": "Show"}[id], "ChannelName": "Zzyzx", "PrePaddingSeconds": 60, "FromANewerServer": "kept"})
	})
	keep := func(of *[]map[string]any, prefix string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var timer map[string]any
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &timer)
			s.mu.Lock()
			defer s.mu.Unlock()
			if !s.deaf && timer["FromANewerServer"] == "kept" {
				timer["Id"] = prefix + text(timer["ProgramId"])
				*of = append(*of, timer)
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
	s.mux.HandleFunc("POST /LiveTv/Timers", keep(&s.timers, "t-"))
	s.mux.HandleFunc("POST /LiveTv/SeriesTimers", keep(&s.series, "s-"))
	drop := func(of *[]map[string]any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			*of = slices.DeleteFunc(*of, func(x map[string]any) bool { return x["Id"] == r.PathValue("id") })
			w.WriteHeader(http.StatusNoContent)
		}
	}
	s.mux.HandleFunc("DELETE /LiveTv/Timers/{id}", drop(&s.timers))
	s.mux.HandleFunc("DELETE /LiveTv/SeriesTimers/{id}", drop(&s.series))

	return s
}

// The Live TV tools list the channels with what is on, the guide with the timer each showing has, and the recordings; a showing is set to record with
// the timer the server offers sent back whole, a series the same way, and a timer is taken off by its id. A showing already set to record, a showing
// the server does not know, a timer it does not list and a server that keeps no timer are each refused.
func TestLiveTV(t *testing.T) {
	t.Parallel()

	for _, jellyfin := range []bool{true, false} {
		s := newLiveTVServer(t, jellyfin)
		cs := session(t, s.fakeServer, Options{EnableWrite: true})

		channels := objects(t, mustCall(t, cs, "livetv_channels", nil)["channels"], "channels")
		if len(channels) != 2 || channels[1]["number"] != "102" || object(t, channels[0]["now"], "now")["name"] != "News" || channels[1]["now"] != nil {
			t.Errorf("jellyfin %v: livetv_channels = %v", jellyfin, channels)
		}

		guide := mustCall(t, cs, "livetv_guide", map[string]any{"channel": "zzyzx two", "hours": 6, "limit": 2, "offset": 2})
		rows := objects(t, guide["programmes"], "programmes")
		if len(rows) != 2 || number(t, guide["total"], "total") != 7 || rows[1]["episode_title"] != "Part 2" || rows[1]["timer_id"] != "t9" || !boolean(t, rows[1]["series"], "series") || rows[1]["channel"] != "Zzyzx Two" {
			t.Errorf("jellyfin %v: livetv_guide = %v", jellyfin, guide)
		}
		if q := lastQuery(t, s.fakeServer, "/LiveTv/Programs"); q.Get("ChannelIds") != "c2" || q.Get("Limit") != "2" || q.Get("StartIndex") != "2" || q.Get("UserId") != "u1" || q.Get("MinEndDate") == "" || q.Get("MaxStartDate") == "" {
			t.Errorf("jellyfin %v: the guide was asked for with %v", jellyfin, q)
		}
		if msg := mustRefuse(t, cs, "livetv_guide", map[string]any{"channel": "Three"}); !strings.Contains(msg, "the channels are 101 Zzyzx One, 102 Zzyzx Two") {
			t.Errorf("jellyfin %v: an unknown channel = %q", jellyfin, msg)
		}
		if recordings := objects(t, mustCall(t, cs, "livetv_recordings", nil)["recordings"], "recordings"); len(recordings) != 1 || recordings[0]["path"] != "/recordings/Show/Part 1.ts" {
			t.Errorf("jellyfin %v: livetv_recordings = %v", jellyfin, recordings)
		}

		if msg := mustRefuse(t, cs, "livetv_record", map[string]any{"programme_id": "nope"}); !strings.Contains(msg, "no timer to offer") || !strings.Contains(msg, "Nothing was changed") {
			t.Errorf("jellyfin %v: recording a showing the server does not know = %q", jellyfin, msg)
		}
		made := object(t, mustCall(t, cs, "livetv_record", map[string]any{"programme_id": "p2"})["timer"], "timer")
		if made["id"] != "t-p2" || made["name"] != "Show" || made["series"] != nil {
			t.Errorf("jellyfin %v: livetv_record = %v", jellyfin, made)
		}
		if msg := mustRefuse(t, cs, "livetv_record", map[string]any{"programme_id": "p2"}); !strings.Contains(msg, "already set to record: timer t-p2") {
			t.Errorf("jellyfin %v: recording it twice = %q", jellyfin, msg)
		}
		whole := object(t, mustCall(t, cs, "livetv_record", map[string]any{"programme_id": "p2", "series": true})["timer"], "timer")
		if whole["id"] != "s-p2" || !boolean(t, whole["series"], "series") {
			t.Errorf("jellyfin %v: livetv_record of a series = %v", jellyfin, whole)
		}
		if timers := objects(t, mustCall(t, cs, "livetv_timers", nil)["timers"], "timers"); len(timers) != 2 || timers[0]["id"] != "t-p2" || !boolean(t, timers[1]["series"], "series") {
			t.Errorf("jellyfin %v: livetv_timers = %v", jellyfin, timers)
		}

		if msg := mustRefuse(t, cs, "livetv_timer_cancel", map[string]any{"id": "nope"}); !strings.Contains(msg, "has no timer") {
			t.Errorf("jellyfin %v: cancelling a timer the server does not list = %q", jellyfin, msg)
		}
		if out := mustCall(t, cs, "livetv_timer_cancel", map[string]any{"id": "s-p2"}); !boolean(t, object(t, out["cancelled"], "cancelled")["series"], "series") || len(s.requests("/LiveTv/SeriesTimers/s-p2")) != 1 {
			t.Errorf("jellyfin %v: livetv_timer_cancel of a series timer = %v", jellyfin, out)
		}
		if out := mustCall(t, cs, "livetv_timer_cancel", map[string]any{"id": "t-p2"}); object(t, out["cancelled"], "cancelled")["name"] != "Show" || len(objects(t, mustCall(t, cs, "livetv_timers", nil)["timers"], "timers")) != 0 {
			t.Errorf("jellyfin %v: livetv_timer_cancel = %v", jellyfin, out)
		}

		s.deaf = true
		if msg := mustRefuse(t, cs, "livetv_record", map[string]any{"programme_id": "p1"}); !strings.Contains(msg, "lists no new timer") {
			t.Errorf("jellyfin %v: a timer the server did not keep = %q", jellyfin, msg)
		}
	}
}
