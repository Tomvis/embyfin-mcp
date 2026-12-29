package tools

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// mediaServer is a canned Jellyfin holding a film with two subtitles and three images, and two songs, one with lyrics beside it. It forgets what it
// is told to delete, as a server does.
type mediaServer struct {
	*fakeServer

	mu      sync.Mutex
	streams map[string][]map[string]any
	images  map[string][]map[string]any
	lyrics  map[string][]map[string]any
	sent    []string
}

func newMediaServer(t *testing.T) *mediaServer {
	t.Helper()

	s := &mediaServer{fakeServer: newFakeServer(t)}
	s.jellyfin = true
	s.streams = map[string][]map[string]any{
		"f1": {{"Index": 0, "Type": "Subtitle", "Language": "eng", "IsExternal": true, "Path": "/media/movies/Film (2000)/Film (2000).eng.srt"}, {"Index": 1, "Type": "Video"}, {"Index": 2, "Type": "Subtitle", "Language": "ger"}},
		"s1": {{"Index": 0, "Type": "Audio"}, {"Index": 1, "Type": "Lyric", "Path": "/media/music/A/B/01 - One.lrc"}},
		"s2": {{"Index": 0, "Type": "Audio"}},
	}
	s.images = map[string][]map[string]any{"f1": {{"ImageType": "Primary", "Path": "/media/movies/Film (2000)/poster.jpg"}, {"ImageType": "Backdrop", "ImageIndex": 0, "Path": "/config/a.jpg"}, {"ImageType": "Backdrop", "ImageIndex": 1, "Path": "/config/b.jpg"}}}
	s.lyrics = map[string][]map[string]any{"s1": {{"Text": "one", "Start": 0}, {"Text": "two", "Start": 25000000}}}
	items := map[string]map[string]any{
		"f1": {"Id": "f1", "Name": "Film", "Type": "Movie", "Path": "/media/movies/Film (2000)/Film (2000).mkv"},
		"s1": {"Id": "s1", "Name": "One", "Type": "Audio", "Path": "/media/music/A/B/01 - One.mp3"},
		"s2": {"Id": "s2", "Name": "Two", "Type": "Audio", "Path": "/media/music/A/B/02 - Two.mp3"},
	}

	s.mux.HandleFunc("GET /Items", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		found := []map[string]any{}
		if id := r.URL.Query().Get("ids"); items[id] != nil {
			row := map[string]any{"MediaSources": []map[string]any{{"Id": id, "Path": items[id]["Path"], "MediaStreams": s.streams[id]}}}
			maps.Copy(row, items[id])
			found = append(found, row)
		}
		writeJSON(t, w, map[string]any{"Items": found, "TotalRecordCount": len(found)})
	})
	s.mux.HandleFunc("GET /Users", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, []map[string]any{{"Id": "u1", "Name": "root", "Policy": map[string]any{"IsAdministrator": true}}})
	})
	s.mux.HandleFunc("GET /Items/{id}", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "Item not found", http.StatusNotFound) })
	s.mux.HandleFunc("DELETE /Videos/{id}/Subtitles/{index}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.sent = append(s.sent, "subtitle "+r.PathValue("id")+" "+r.PathValue("index"))
		s.streams[r.PathValue("id")] = slices.DeleteFunc(s.streams[r.PathValue("id")], func(m map[string]any) bool { return m["Type"] == "Subtitle" && m["Path"] != nil })
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("GET /Items/{id}/Images", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(t, w, s.images[r.PathValue("id")])
	})
	s.mux.HandleFunc("DELETE /Items/{id}/Images/{type}/{index}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.sent = append(s.sent, "image "+r.PathValue("type")+" "+r.PathValue("index"))
		if r.PathValue("type") == "Primary" {
			s.images[r.PathValue("id")] = s.images[r.PathValue("id")][1:]
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("GET /Audio/{id}/Lyrics", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.lyrics[r.PathValue("id")] == nil {
			http.Error(w, "Not Found", http.StatusNotFound)
			return
		}
		writeJSON(t, w, map[string]any{"Lyrics": s.lyrics[r.PathValue("id")]})
	})
	s.mux.HandleFunc("POST /Audio/{id}/Lyrics", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		id := r.PathValue("id")
		s.sent = append(s.sent, "lyrics "+id+" "+r.URL.Query().Get("fileName"))
		s.lyrics[id] = []map[string]any{{"Text": "la"}}
		s.streams[id] = append(s.streams[id], map[string]any{"Index": 1, "Type": "Lyric", "Path": "/config/metadata/" + id + ".txt"})
		writeJSON(t, w, map[string]any{"Lyrics": s.lyrics[id]})
	})
	s.mux.HandleFunc("DELETE /Audio/{id}/Lyrics", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		id := r.PathValue("id")
		s.sent = append(s.sent, "no lyrics "+id)
		delete(s.lyrics, id)
		s.streams[id] = slices.DeleteFunc(s.streams[id], func(m map[string]any) bool { return m["Type"] == "Lyric" })
		w.WriteHeader(http.StatusNoContent)
	})

	return s
}

// was is what the canned server was told to change since the last look.
func (s *mediaServer) was() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := strings.Join(s.sent, "; ")
	s.sent = nil

	return out
}

// item_subtitle_delete deletes only a subtitle held in a file of its own, and only when told to twice.
func TestSubtitleDelete(t *testing.T) {
	t.Parallel()

	s := newMediaServer(t)
	cs := session(t, s.fakeServer, Options{EnableWrite: true, EnableDelete: true})

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"id": "zz", "index": 0}, "no item with id zz"},
		{map[string]any{"id": "f1"}, "its subtitles are 0 (eng, /media/movies/Film (2000)/Film (2000).eng.srt); 2 (ger, inside the video file)"},
		{map[string]any{"id": "f1", "index": 1, "confirm": true}, "has no subtitle at index 1"},
		{map[string]any{"id": "f1", "index": 2, "confirm": true}, "is inside the video file"},
		{map[string]any{"id": "f1", "index": 0}, "without confirm=true: nothing was changed. It would delete the file /media/movies/Film (2000)/Film (2000).eng.srt"},
		{map[string]any{"id": "s2", "index": 0, "confirm": true}, "it has no subtitles"},
	} {
		if msg := mustRefuse(t, cs, "item_subtitle_delete", tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("item_subtitle_delete %v = %q, want %q in it", tc.args, msg, tc.want)
		}
	}
	if sent := s.was(); sent != "" {
		t.Fatalf("a refused item_subtitle_delete sent %q", sent)
	}

	out := mustCall(t, cs, "item_subtitle_delete", map[string]any{"id": "f1", "index": 0, "confirm": true})
	left, ok := out["remaining"].([]any)
	if !ok || len(left) != 1 || out["deleted"] != "/media/movies/Film (2000)/Film (2000).eng.srt" || out["language"] != "eng" || s.was() != "subtitle f1 0" {
		t.Errorf("item_subtitle_delete = %v", out)
	}
}

// item_artwork_delete refuses an image the item has not, which both servers answer yes for, and names the file before it deletes it.
func TestArtworkDelete(t *testing.T) {
	t.Parallel()

	s := newMediaServer(t)
	cs := session(t, s.fakeServer, Options{EnableWrite: true, EnableDelete: true})

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"id": "f1", "type": " "}, "give the type of the image"},
		{map[string]any{"id": "f1", "type": "Logo", "confirm": true}, "has no Logo image at index 0: it has Primary 0, Backdrop 0, Backdrop 1"},
		{map[string]any{"id": "f1", "type": "backdrop", "index": 2, "confirm": true}, "has no backdrop image at index 2"},
		{map[string]any{"id": "f1", "type": "primary"}, "without confirm=true: nothing was changed. It would delete /media/movies/Film (2000)/poster.jpg"},
	} {
		if msg := mustRefuse(t, cs, "item_artwork_delete", tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("item_artwork_delete %v = %q, want %q in it", tc.args, msg, tc.want)
		}
	}
	if sent := s.was(); sent != "" {
		t.Fatalf("a refused item_artwork_delete sent %q", sent)
	}

	out := mustCall(t, cs, "item_artwork_delete", map[string]any{"id": "f1", "type": "primary", "confirm": true})
	deleted, _ := out["deleted"].(map[string]any) //nolint:revive // a missing answer fails the check below
	if left, ok := out["remaining"].([]any); !ok || len(left) != 2 || deleted["Path"] != "/media/movies/Film (2000)/poster.jpg" || s.was() != "image Primary 0" {
		t.Errorf("item_artwork_delete = %v", out)
	}
	// the server says yes and the image is still there: said, and not as a delete
	if msg := mustRefuse(t, cs, "item_artwork_delete", map[string]any{"id": "f1", "type": "Backdrop", "index": 1, "confirm": true}); !strings.Contains(msg, "as many Backdrop images as before") {
		t.Errorf("a delete the server did not do = %q", msg)
	}
}

// The lyrics tools read a song's lyrics, give them to a song that has none and to no other, and delete them when told to twice.
func TestLyrics(t *testing.T) {
	t.Parallel()

	s := newMediaServer(t)
	cs := session(t, s.fakeServer, Options{EnableWrite: true, EnableDelete: true})

	out := mustCall(t, cs, "item_lyrics", map[string]any{"id": "s1"})
	lines, ok := out["lines"].([]any)
	if !ok || len(lines) != 2 || !boolean(t, out["timed"], "timed") || out["file"] != "/media/music/A/B/01 - One.lrc" {
		t.Fatalf("item_lyrics = %v", out)
	}
	if second, ok := lines[1].(map[string]any); !ok || second["text"] != "two" || second["start_s"] != 2.5 {
		t.Errorf("the second line = %v", lines[1])
	}
	if out := mustCall(t, cs, "item_lyrics", map[string]any{"id": "s2"}); len(texts(out["lines"])) != 0 || boolean(t, out["timed"], "timed") {
		t.Errorf("item_lyrics of a song with none = %v", out)
	}

	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"item_lyrics", map[string]any{"id": "f1"}, "is a Movie, and only a song has lyrics"},
		{"item_lyrics_set", map[string]any{"id": "s2", "text": "  "}, "give the lyrics as text"},
		{"item_lyrics_set", map[string]any{"id": "s1", "text": "la"}, "has lyrics already, read from /media/music/A/B/01 - One.lrc"},
		{"item_lyrics_delete", map[string]any{"id": "s2", "confirm": true}, "has no lyrics"},
		{"item_lyrics_delete", map[string]any{"id": "s1"}, "without confirm=true: nothing was changed. It would delete the file /media/music/A/B/01 - One.lrc"},
	} {
		if msg := mustRefuse(t, cs, tc.tool, tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("%s %v = %q, want %q in it", tc.tool, tc.args, msg, tc.want)
		}
	}
	if sent := s.was(); sent != "" {
		t.Fatalf("a refused lyrics call sent %q", sent)
	}

	// a time at the head of a line makes them timed, and the file's name says which to the server
	if out := mustCall(t, cs, "item_lyrics_set", map[string]any{"id": "s2", "text": "[00:01.00]one\n[00:02.50]two"}); !boolean(t, out["timed"], "timed") || out["lines"] != float64(1) || s.was() != "lyrics s2 lyrics.lrc" {
		t.Errorf("item_lyrics_set with times = %v", out)
	}
	if out := mustCall(t, cs, "item_lyrics_delete", map[string]any{"id": "s2", "confirm": true}); out["deleted"] != "/config/metadata/s2.txt" || s.was() != "no lyrics s2" {
		t.Errorf("item_lyrics_delete = %v", out)
	}
	if out := mustCall(t, cs, "item_lyrics_set", map[string]any{"id": "s2", "text": "one\ntwo"}); boolean(t, out["timed"], "timed") || s.was() != "lyrics s2 lyrics.txt" {
		t.Errorf("item_lyrics_set with plain lines = %v", out)
	}
}

// On Emby the lyrics tools say where a song's lyrics are held and ask the server nothing more.
func TestLyricsOnEmby(t *testing.T) {
	t.Parallel()

	s := newFakeServer(t)
	s.mux.HandleFunc("GET /Items", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{{"Id": "9", "Name": "One", "Type": "Audio"}}, "TotalRecordCount": 1})
	})
	cs := session(t, s, Options{EnableWrite: true, EnableDelete: true})

	for tool, args := range map[string]map[string]any{"item_lyrics": {"id": "9"}, "item_lyrics_set": {"id": "9", "text": "la"}, "item_lyrics_delete": {"id": "9", "confirm": true}} {
		if msg := mustRefuse(t, cs, tool, args); !strings.Contains(msg, "on Jellyfin alone") {
			t.Errorf("%s on Emby = %q", tool, msg)
		}
	}
}
