//go:build acceptance

package tools_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/go-kt/test/env"

	"github.com/katbyte/embyfin-mcp/lib/testenv"
)

// tvGuide is an XMLTV guide of two channels, an hour a showing: news on the first from an hour ago, and a series on the second that starts two hours
// from now, so nothing set to record here is on yet and no recording starts.
func tvGuide(now time.Time) []byte {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<tv>\n<channel id=\"zz.one\"><display-name>Zzyzx One</display-name></channel>\n<channel id=\"zz.two\"><display-name>Zzyzx Two</display-name></channel>\n")
	hour := now.UTC().Truncate(time.Hour)
	const stamp = "20060102150405 +0000"
	for i := -1; i < 30; i++ {
		start, stop := hour.Add(time.Duration(i)*time.Hour).Format(stamp), hour.Add(time.Duration(i+1)*time.Hour).Format(stamp)
		fmt.Fprintf(&b, "<programme start=%q stop=%q channel=\"zz.one\"><title lang=\"en\">Zzyzx News Hour %d</title></programme>\n", start, stop, i)
		if i < 2 {
			continue
		}
		fmt.Fprintf(&b, "<programme start=%q stop=%q channel=\"zz.two\"><title lang=\"en\">Zzyzx Show</title><sub-title lang=\"en\">Part %d</sub-title><episode-num system=\"onscreen\">S01E%02d</episode-num></programme>\n", start, stop, i+2, i+2)
	}
	b.WriteString("</tv>\n")

	return []byte(b.String())
}

// Live TV, on a Jellyfin given a tuner of two channels and a guide from two files: the channels are listed with what is on, the guide lists one
// channel's showings soonest first, a showing is set to record and its timer listed, a series is, and each timer is taken off again. An Emby without
// Emby Premiere lists none of it, and says why.
func TestLiveTV(t *testing.T) {
	if !isJellyfin() {
		if out := suite.Call(t, "livetv_channels", nil); len(acctest.RowsOf(out["channels"])) != 0 || !strings.Contains(acctest.Str(out["note"]), "Emby Premiere") {
			t.Errorf("livetv_channels on an Emby without Premiere = %v", out)
		}
		if out := suite.Call(t, "livetv_guide", nil); len(acctest.RowsOf(out["programmes"])) != 0 || acctest.Str(out["note"]) == "" {
			t.Errorf("livetv_guide on an Emby without Premiere = %v", out)
		}
		if out := suite.Call(t, "livetv_timers", nil); len(acctest.RowsOf(out["timers"])) != 0 {
			t.Errorf("livetv_timers on an Emby without Premiere = %v", out)
		}
		if out := suite.Call(t, "livetv_recordings", nil); len(acctest.RowsOf(out["recordings"])) != 0 {
			t.Errorf("livetv_recordings on an Emby without Premiere = %v", out)
		}
		if msg := suite.CallErr(t, "livetv_record", map[string]any{"programme_id": "zzyzx-no-such-showing"}); !strings.Contains(msg, "no timer to offer") {
			t.Errorf("livetv_record of a showing the server does not know = %q", msg)
		}
		if msg := suite.CallErr(t, "livetv_timer_cancel", map[string]any{"id": "zzyzx-no-such-timer"}); !strings.Contains(msg, "has no timer") {
			t.Errorf("livetv_timer_cancel of a timer the server does not list = %q", msg)
		}

		return
	}
	if testenv.DataDir() == "" {
		t.Skip("EMBYFIN_TEST_DATA is not set")
	}

	// the tuner's channels name streams nobody plays here; anything the server asks of that host is answered, not looked up
	const host = "zzyzx-tv.test"
	t.Cleanup(proxy.Serve(host, http.NotFoundHandler()))
	dir := filepath.Join(testenv.DataDir(), "livetv")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	env.Mkdir(t, testenv.DataDir(), dir)
	env.WriteFile(t, filepath.Join(dir, "zz.m3u"), []byte("#EXTM3U\n#EXTINF:-1 tvg-id=\"zz.one\" tvg-chno=\"101\" tvg-name=\"Zzyzx One\",Zzyzx One\nhttp://"+host+"/one.ts\n#EXTINF:-1 tvg-id=\"zz.two\" tvg-chno=\"102\" tvg-name=\"Zzyzx Two\",Zzyzx Two\nhttp://"+host+"/two.ts\n"))
	env.WriteFile(t, filepath.Join(dir, "guide.xml"), tvGuide(time.Now()))

	// a tuner and a guide, set up the way the server's dashboard sets them up
	add := func(path string, body map[string]any) {
		status, raw := apiAs(t, http.MethodPost, path, "", "", body)
		var made struct {
			ID string `json:"Id"`
		}
		if err := json.Unmarshal(raw, &made); err != nil || status != http.StatusOK || made.ID == "" {
			t.Fatalf("POST %s: HTTP %d: %s", path, status, raw)
		}
		t.Cleanup(func() {
			_, _ = apiAs(t, http.MethodDelete, path+"?id="+url.QueryEscape(made.ID), "", "", nil)
			suite.Call(t, "task_run", map[string]any{"task": "Refresh Guide"})
		})
	}
	add("/LiveTv/TunerHosts", map[string]any{"Type": "m3u", "Url": "/media/livetv/zz.m3u", "FriendlyName": "Zzyzx tuner", "TunerCount": 1})
	add("/LiveTv/ListingProviders", map[string]any{"Type": "xmltv", "Path": "/media/livetv/guide.xml", "EnableAllTuners": true})
	suite.Call(t, "task_run", map[string]any{"task": "Refresh Guide"})

	var channels []map[string]any
	if !acctest.Eventually(func() bool {
		out, err := suite.Invoke("livetv_channels", nil)
		channels = acctest.RowsOf(out["channels"])
		return err == nil && len(channels) == 2 && channels[0]["now"] != nil
	}) {
		t.Fatalf("livetv_channels = %v, want the tuner's two channels with what the first is showing", channels)
	}
	if acctest.Str(channels[0]["name"]) != "Zzyzx One" || acctest.Str(channels[0]["number"]) != "101" || acctest.Str(channels[1]["number"]) != "102" || !strings.HasPrefix(acctest.Str(acctest.Object(t, channels[0]["now"], "now")["name"]), "Zzyzx News") || channels[1]["now"] != nil {
		t.Errorf("livetv_channels = %v", channels)
	}

	guide := suite.Call(t, "livetv_guide", map[string]any{"channel": "zzyzx two", "hours": 6})
	rows := acctest.Rows(t, guide["programmes"], "programmes")
	if len(rows) < 4 || acctest.Num(t, guide["total"], "total") != len(rows) {
		t.Fatalf("livetv_guide of one channel for six hours = %d rows of %v", len(rows), guide["total"])
	}
	for i, row := range rows {
		if acctest.Str(row["channel"]) != "Zzyzx Two" || acctest.Str(row["name"]) != "Zzyzx Show" || !strings.HasPrefix(acctest.Str(row["episode_title"]), "Part ") || !acctest.BoolOf(row["series"]) || (i > 0 && acctest.Str(row["start"]) <= acctest.Str(rows[i-1]["start"])) {
			t.Errorf("guide row %d = %v, want the second channel's series, soonest first", i, row)
		}
	}
	if byNumber := suite.Call(t, "livetv_guide", map[string]any{"channel": "101", "hours": 6, "limit": 2, "offset": 1}); len(acctest.RowsOf(byNumber["programmes"])) != 2 || !strings.HasPrefix(acctest.Str(acctest.RowsOf(byNumber["programmes"])[0]["name"]), "Zzyzx News") || acctest.Num(t, byNumber["total"], "total") < 5 {
		t.Errorf("livetv_guide of the first channel by its number, a page of two = %v", byNumber)
	}
	if msg := suite.CallErr(t, "livetv_guide", map[string]any{"channel": "Zzyzx Nine"}); !strings.Contains(msg, "the channels are 101 Zzyzx One, 102 Zzyzx Two") {
		t.Errorf("the guide of a channel there is not = %q", msg)
	}

	// one showing, a few hours off, set to record; nothing here may leave a library behind, as a recording that starts does
	libraries := len(acctest.Rows(t, suite.Call(t, "library_list", nil)["libraries"], "libraries"))
	showing := acctest.Str(rows[1]["id"])
	listed := func() []map[string]any {
		return acctest.Rows(t, suite.Call(t, "livetv_timers", nil)["timers"], "timers")
	}
	t.Cleanup(func() {
		for _, timer := range listed() {
			_, _ = suite.Invoke("livetv_timer_cancel", map[string]any{"id": timer["id"]})
		}
	})
	timer := acctest.Object(t, suite.Call(t, "livetv_record", map[string]any{"programme_id": showing})["timer"], "timer")
	if acctest.Str(timer["id"]) == "" || acctest.Str(timer["name"]) != "Zzyzx Show" || acctest.Str(timer["channel"]) != "Zzyzx Two" || acctest.Str(timer["programme_id"]) != showing || acctest.BoolOf(timer["series"]) {
		t.Fatalf("livetv_record = %v", timer)
	}
	if now := listed(); len(now) != 1 || acctest.Str(now[0]["id"]) != acctest.Str(timer["id"]) {
		t.Errorf("livetv_timers = %v, want the one timer", now)
	}
	if again := acctest.Rows(t, suite.Call(t, "livetv_guide", map[string]any{"channel": "102", "hours": 6})["programmes"], "programmes"); acctest.Str(again[1]["timer_id"]) != acctest.Str(timer["id"]) || acctest.Str(again[0]["timer_id"]) != "" {
		t.Errorf("the guide after: the showing's timer is %q and the one before it has %q", again[1]["timer_id"], again[0]["timer_id"])
	}
	if msg := suite.CallErr(t, "livetv_record", map[string]any{"programme_id": showing}); !strings.Contains(msg, "already set to record") {
		t.Errorf("recording the showing twice = %q", msg)
	}
	if msg := suite.CallErr(t, "livetv_record", map[string]any{"programme_id": "zzyzx-no-such-showing"}); !strings.Contains(msg, "no timer to offer") {
		t.Errorf("recording a showing the server does not know = %q", msg)
	}

	// and the whole series
	series := suite.Call(t, "livetv_record", map[string]any{"programme_id": showing, "series": true})
	whole := acctest.Object(t, series["timer"], "timer")
	if !acctest.BoolOf(whole["series"]) || acctest.Str(whole["id"]) == "" || acctest.Str(whole["id"]) == acctest.Str(timer["id"]) || acctest.Str(series["note"]) == "" {
		t.Fatalf("livetv_record of the series = %v", series)
	}

	if msg := suite.CallErr(t, "livetv_timer_cancel", map[string]any{"id": "zzyzx-no-such-timer"}); !strings.Contains(msg, "has no timer") {
		t.Errorf("cancelling a timer the server does not list = %q", msg)
	}
	if out := suite.Call(t, "livetv_timer_cancel", map[string]any{"id": whole["id"]}); !acctest.BoolOf(acctest.Object(t, out["cancelled"], "cancelled")["series"]) {
		t.Errorf("livetv_timer_cancel of the series timer = %v", out)
	}
	for _, left := range listed() {
		if acctest.BoolOf(left["series"]) {
			t.Errorf("the series timer is still listed: %v", left)

			continue
		}
		suite.Call(t, "livetv_timer_cancel", map[string]any{"id": left["id"]})
	}
	if now := listed(); len(now) != 0 {
		t.Errorf("livetv_timers after every timer was cancelled = %v", now)
	}
	if out := suite.Call(t, "livetv_recordings", nil); acctest.Num(t, out["total"], "total") != 0 {
		t.Errorf("livetv_recordings with nothing recorded = %v", out)
	}
	if now := acctest.Rows(t, suite.Call(t, "library_list", nil)["libraries"], "libraries"); len(now) != libraries {
		t.Errorf("there were %d libraries and now there are %d: %v", libraries, len(now), now)
	}
}
