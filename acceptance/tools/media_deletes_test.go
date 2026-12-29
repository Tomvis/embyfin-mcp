//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/go-kt/test/env"

	"github.com/katbyte/embyfin-mcp/lib/testenv"
)

// gone reports whether a file under the media folder is no longer on disk.
func gone(t *testing.T, path string) bool {
	t.Helper()

	_, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	return err != nil
}

// firstIndex reads the index of the first subtitle item_subtitle_delete lists: "2 (en, /media/...)".
func firstIndex(t *testing.T, listed string) int {
	t.Helper()

	number, _, _ := strings.Cut(listed, " ")
	index, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("no index leads %q", listed)
	}

	return index
}

// item_subtitle_delete and item_artwork_delete delete the file beside the media, on both servers: a film's subtitle file and its poster.jpg are gone
// from disk afterwards. Primer, staged with both as TestItemDelete stages it, but under The Thirteenth Floor's ids: Jellyfin looks the film up on its
// providers after these deletes (12.4), and that film's lookups are ones the proxy has to replay.
func TestASubtitleAndAPosterAreDeletedFromDisk(t *testing.T) {
	if testenv.DataDir() == "" {
		t.Skip("EMBYFIN_TEST_DATA is not set")
	}
	have := typeCount(t, "Messy Movies", "Movie")
	const name = "Primer (2004)"
	dir := filepath.Join(testenv.DataDir(), "messy-movies", name)
	srt, poster := filepath.Join(dir, name+".eng.srt"), filepath.Join(dir, "poster.jpg")
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
		if err := scanUntil("Messy Movies", have); err != nil {
			t.Error(err)
		}
	})
	env.Mkdir(t, testenv.DataDir(), dir)
	env.WriteFile(t, filepath.Join(dir, name+".mp4"), fixtureVideo(t, "messy-movies", messyArrival, messyArrival+".mp4"))
	env.WriteFile(t, filepath.Join(dir, "movie.nfo"), movieNfo("Primer", 2004, "1090", "tt0139809"))
	env.WriteFile(t, poster, fixtureVideo(t, "messy-movies", messyBladeRunner, "poster.jpg"))
	env.WriteFile(t, srt, fixtureVideo(t, "movies", "The Thirteenth Floor (1999)", "The Thirteenth Floor (1999).eng.srt"))
	if err := scanUntil("Messy Movies", have+1); err != nil {
		t.Fatal(err)
	}
	id := findItem(t, "Messy Movies", "Movie", "Primer")
	inServer := "/media/messy-movies/" + name + "/"

	// with no index it lists the film's subtitles, which is where the index comes from
	listing := suite.CallErr(t, "item_subtitle_delete", map[string]any{"id": id})
	_, after, found := strings.Cut(listing, "its subtitles are ")
	if !found || !strings.Contains(after, inServer+name+".eng.srt") {
		t.Fatalf("item_subtitle_delete with no index = %q, want it to list the subtitle file", listing)
	}
	index := firstIndex(t, after)
	if msg := suite.CallErr(t, "item_subtitle_delete", map[string]any{"id": id, "index": index}); !strings.Contains(msg, "without confirm=true") || gone(t, srt) {
		t.Fatalf("item_subtitle_delete without confirm = %q, and the file is gone: %v", msg, gone(t, srt))
	}
	if msg := suite.CallErr(t, "item_subtitle_delete", map[string]any{"id": id, "index": index + 7, "confirm": true}); !strings.Contains(msg, "has no subtitle at index") {
		t.Errorf("item_subtitle_delete of an index that is no subtitle's = %q", msg)
	}
	deleted := suite.Call(t, "item_subtitle_delete", map[string]any{"id": id, "index": index, "confirm": true})
	if acctest.Str(deleted["deleted"]) != inServer+name+".eng.srt" || len(acctest.RowsOf(deleted["remaining"])) != 0 || !gone(t, srt) {
		t.Errorf("item_subtitle_delete = %v, and the file is gone from disk: %v", deleted, gone(t, srt))
	}

	// the poster beside the film: named before it is deleted, and gone from disk after
	if msg := suite.CallErr(t, "item_artwork_delete", map[string]any{"id": id, "type": "Primary"}); !strings.Contains(msg, "It would delete "+inServer+"poster.jpg") || gone(t, poster) {
		t.Fatalf("item_artwork_delete without confirm = %q, and the file is gone: %v", msg, gone(t, poster))
	}
	if msg := suite.CallErr(t, "item_artwork_delete", map[string]any{"id": id, "type": "Backdrop", "index": 9, "confirm": true}); !strings.Contains(msg, "has no Backdrop image at index 9") {
		t.Errorf("item_artwork_delete of an image the film has not = %q", msg)
	}
	removed := suite.Call(t, "item_artwork_delete", map[string]any{"id": id, "type": "primary", "confirm": true})
	if acctest.Str(acctest.Object(t, removed["deleted"], "deleted")["Path"]) != inServer+"poster.jpg" || !gone(t, poster) {
		t.Errorf("item_artwork_delete = %v, and the file is gone from disk: %v", removed, gone(t, poster))
	}
	for _, image := range acctest.RowsOf(suite.Call(t, "item_artwork", map[string]any{"id": id})["current"]) {
		if acctest.Str(image["ImageType"]) == "Primary" {
			t.Errorf("the film still has a poster after item_artwork_delete: %v", image)
		}
	}
}

// A song's lyrics. Jellyfin reads them, takes new ones into its own store, and deletes the file they are in, the one beside the song too; Emby holds
// the file beside a song as a subtitle of the song, which item_subtitle_delete deletes. Either way the file is gone from disk, so the fixture's is
// put back afterwards.
func TestASongsLyrics(t *testing.T) {
	if testenv.DataDir() == "" {
		t.Skip("EMBYFIN_TEST_DATA is not set")
	}
	const album = "/media/music/SirensCeol/Afterworld (2016)/"
	file := filepath.Join(testenv.DataDir(), "music", "SirensCeol", "Afterworld (2016)", "02 - The Future We Built.lrc")
	kept, err := os.ReadFile(file) //nolint:gosec // the fixture's own file
	if err != nil {
		t.Fatal(err)
	}
	with, without := findItem(t, "Music", "Audio", "The Future We Built"), findItem(t, "Music", "Audio", "Welcome to the Afterworld")
	listsFile := func() bool {
		_, err := suite.Invoke("item_subtitle_delete", map[string]any{"id": with})

		return err != nil && strings.Contains(err.Error(), "The Future We Built.lrc")
	}
	read := func() bool {
		out, err := suite.Invoke("item_lyrics", map[string]any{"id": with})

		return err == nil && len(acctest.RowsOf(out["lines"])) == 2
	}
	t.Cleanup(func() {
		env.WriteFile(t, file, kept)
		back := read
		if !isJellyfin() {
			back = listsFile
		}
		if err := suite.ScanUntilTrue("Music", back); err != nil {
			t.Errorf("the fixture's lyrics did not come back: %v", err)
		}
	})

	if !isJellyfin() {
		for tool, args := range map[string]map[string]any{"item_lyrics": {"id": with}, "item_lyrics_set": {"id": without, "text": "la"}, "item_lyrics_delete": {"id": with, "confirm": true}} {
			if msg := suite.CallErr(t, tool, args); !strings.Contains(msg, "on Jellyfin alone") {
				t.Errorf("%s on Emby = %q", tool, msg)
			}
		}
		listing := suite.CallErr(t, "item_subtitle_delete", map[string]any{"id": with})
		_, after, found := strings.Cut(listing, "its subtitles are ")
		if !found || !strings.Contains(after, album+"02 - The Future We Built.lrc") {
			t.Fatalf("item_subtitle_delete of a song with no index = %q, want it to list the lyrics file", listing)
		}
		deleted := suite.Call(t, "item_subtitle_delete", map[string]any{"id": with, "index": firstIndex(t, after), "confirm": true})
		if acctest.Str(deleted["deleted"]) != album+"02 - The Future We Built.lrc" || !gone(t, file) {
			t.Errorf("item_subtitle_delete of a song's lyrics = %v, and the file is gone from disk: %v", deleted, gone(t, file))
		}

		return
	}

	// the song with a file beside it: two lines, each with its time
	lyrics := suite.Call(t, "item_lyrics", map[string]any{"id": with})
	lines := acctest.RowsOf(lyrics["lines"])
	if len(lines) != 2 || !acctest.BoolOf(lyrics["timed"]) || acctest.Str(lyrics["file"]) != album+"02 - The Future We Built.lrc" || acctest.Str(lines[1]["text"]) != "standing in for a song" || lines[1]["start_s"] != 0.5 {
		t.Errorf("item_lyrics = %v", lyrics)
	}
	if msg := suite.CallErr(t, "item_lyrics_set", map[string]any{"id": with, "text": "la"}); !strings.Contains(msg, "has lyrics already") {
		t.Errorf("item_lyrics_set on a song that has lyrics = %q", msg)
	}
	if msg := suite.CallErr(t, "item_lyrics", map[string]any{"id": findItem(t, "Movies", "Movie", "Arrival")}); !strings.Contains(msg, "only a song has lyrics") {
		t.Errorf("item_lyrics of a film = %q", msg)
	}

	// the song with none: plain lines go into the server's own store, not beside the song, and are read back
	if none := suite.Call(t, "item_lyrics", map[string]any{"id": without}); len(acctest.RowsOf(none["lines"])) != 0 {
		t.Fatalf("item_lyrics of a song with none = %v", none)
	}
	t.Cleanup(func() { _, _ = suite.Invoke("item_lyrics_delete", map[string]any{"id": without, "confirm": true}) })
	set := suite.Call(t, "item_lyrics_set", map[string]any{"id": without, "text": "first line\nsecond line"})
	if acctest.BoolOf(set["timed"]) || acctest.Num(t, set["lines"], "lines") != 2 || strings.HasPrefix(acctest.Str(set["file"]), "/media/") || acctest.Str(set["file"]) == "" {
		t.Errorf("item_lyrics_set = %v, want two plain lines kept outside the media folder", set)
	}
	if msg := suite.CallErr(t, "item_lyrics_delete", map[string]any{"id": without}); !strings.Contains(msg, "without confirm=true") {
		t.Errorf("item_lyrics_delete without confirm = %q", msg)
	}
	if out := suite.Call(t, "item_lyrics_delete", map[string]any{"id": without, "confirm": true}); acctest.Str(out["deleted"]) != acctest.Str(set["file"]) {
		t.Errorf("item_lyrics_delete = %v, want it to name %v", out, set["file"])
	}
	// timed this time, told by the time at the head of each line
	if timed := suite.Call(t, "item_lyrics_set", map[string]any{"id": without, "text": "[00:01.00]first line\n[00:02.50]second line"}); !acctest.BoolOf(timed["timed"]) || acctest.Num(t, timed["lines"], "lines") != 2 {
		t.Errorf("item_lyrics_set with times = %v", timed)
	}
	if msg := suite.CallErr(t, "item_lyrics_delete", map[string]any{"id": findItem(t, "Music", "Audio", "A Grand Illusion"), "confirm": true}); !strings.Contains(msg, "has no lyrics") {
		t.Errorf("item_lyrics_delete of a song with none = %q", msg)
	}

	// the file beside the song is deleted from disk
	if out := suite.Call(t, "item_lyrics_delete", map[string]any{"id": with, "confirm": true}); acctest.Str(out["deleted"]) != album+"02 - The Future We Built.lrc" || !gone(t, file) {
		t.Errorf("item_lyrics_delete of lyrics beside the song = %v, and the file is gone from disk: %v", out, gone(t, file))
	}
}
