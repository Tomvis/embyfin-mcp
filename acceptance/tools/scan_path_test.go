//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/go-kt/test/env"

	"github.com/katbyte/embyfin-mcp/lib/testenv"
)

// library_scan with a path has the server read one folder and no more: a film's folder just written becomes an item, and the same folder taken away
// takes the item with it, each once the server's library monitor has waited out its delay (90 seconds on Emby 4.10, 60 on Jellyfin 12.4), with no
// scan of the library asked for in between.
func TestOneFolderIsScanned(t *testing.T) {
	if testenv.DataDir() == "" {
		t.Skip("EMBYFIN_TEST_DATA is not set")
	}
	have := typeCount(t, "Messy Movies", "Movie")
	const name = "Zzyzx Road (2006)"
	dir, server := filepath.Join(testenv.DataDir(), "messy-movies", name), "/media/messy-movies/"+name
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
		if err := scanUntil("Messy Movies", have); err != nil {
			t.Error(err)
		}
	})
	// the film is there, or is not, within the server's delay and a minute more
	becomes := func(want int, delay int) bool {
		for range delay + 60 {
			if typeCount(t, "Messy Movies", "Movie") == want {
				return true
			}
			time.Sleep(time.Second)
		}

		return false
	}

	if msg := suite.CallErr(t, "library_scan", map[string]any{"path": "/media/nowhere/" + name}); !strings.Contains(msg, "is in no library's folder") {
		t.Errorf("library_scan of a path in no library = %q", msg)
	}
	if msg := suite.CallErr(t, "library_scan", map[string]any{"path": server, "library": "Movies"}); !strings.Contains(msg, "is in the library Messy Movies, not Movies") {
		t.Errorf("library_scan of a path in another library than the one named = %q", msg)
	}

	env.Mkdir(t, testenv.DataDir(), dir)
	env.WriteFile(t, filepath.Join(dir, name+".mp4"), fixtureVideo(t, "messy-movies", messyArrival, messyArrival+".mp4"))
	env.WriteFile(t, filepath.Join(dir, "movie.nfo"), movieNfo("Zzyzx Road", 2006, "", ""))
	asked := suite.Call(t, "library_scan", map[string]any{"path": server})
	delay := acctest.Num(t, asked["delay_s"], "delay_s")
	if want := map[bool]int{false: 90, true: 60}[isJellyfin()]; delay != want || acctest.Str(asked["library"]) != "Messy Movies" || acctest.Str(asked["path"]) != server {
		t.Fatalf("library_scan with a path = %v, want a delay of %d seconds in Messy Movies", asked, want)
	}
	if !becomes(have+1, delay) {
		t.Fatalf("the film in the folder the server was told of did not appear in %d seconds and a minute", delay)
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	suite.Call(t, "library_scan", map[string]any{"path": server})
	if !becomes(have, delay) {
		t.Errorf("the film whose folder was taken away was still there %d seconds and a minute after the server was told", delay)
	}
}
