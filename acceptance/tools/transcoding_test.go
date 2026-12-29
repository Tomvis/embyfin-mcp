//go:build acceptance

package tools_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// How the server transcodes is listed by server_config and changed by server_config_edit on both servers: two settings are changed and read back from
// the server itself, where every other setting of the document is as it was, a value out of bounds is refused before anything is sent, and the
// settings are put back.
func TestTheServersTranscodingSettings(t *testing.T) {
	read := func() map[string]any {
		status, raw := apiAs(t, http.MethodGet, "/System/Configuration/encoding", "", "", nil)
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil || status != http.StatusOK {
			t.Fatalf("reading how the server transcodes: HTTP %d: %v", status, err)
		}

		return doc
	}
	before := read()
	throttling := acctest.BoolOf(before["EnableThrottling"])

	out := suite.Call(t, "server_config", map[string]any{"groups": []any{"transcoding"}})
	listed := acctest.Object(t, acctest.Object(t, out["groups"], "groups")["transcoding"], "transcoding")
	if len(listed) != len(before) || !reflect.DeepEqual(listed["Encoding.H264Crf"], before["H264Crf"]) || !slices.Contains(acctest.Texts(out["editable"]), "Encoding.EnableThrottling") {
		t.Fatalf("server_config lists %d transcoding settings of the server's %d: %v", len(listed), len(before), listed)
	}

	// put back to what a server just set up has, whatever happens below
	suite.PutBack(t, "server_config_edit", map[string]any{"set": map[string]any{"Encoding.EnableThrottling": throttling, "Encoding.H264Crf": before["H264Crf"]}})
	set := map[string]any{"set": map[string]any{"Encoding.EnableThrottling": !throttling, "Encoding.H264Crf": 24}}
	edited := suite.Call(t, "server_config_edit", set)
	changed := acctest.Rows(t, edited["changed"], "changed")
	if len(changed) != 2 || acctest.Str(changed[0]["setting"]) != "Encoding.EnableThrottling" || acctest.BoolOf(changed[0]["after"]) == throttling || acctest.Num(t, changed[1]["after"], "after") != 24 || len(acctest.Texts(edited["unchanged"])) != 0 {
		t.Errorf("server_config_edit = %v", edited)
	}
	after := read()
	var differ []string
	for setting := range before {
		if !reflect.DeepEqual(before[setting], after[setting]) {
			differ = append(differ, setting)
		}
	}
	slices.Sort(differ)
	if len(after) != len(before) || !slices.Equal(differ, []string{"EnableThrottling", "H264Crf"}) || acctest.BoolOf(after["EnableThrottling"]) == throttling {
		t.Errorf("settings that differ on the server after the change = %v, of %d before and %d after", differ, len(before), len(after))
	}
	if again := suite.Call(t, "server_config_edit", set); len(acctest.RowsOf(again["changed"])) != 0 || len(acctest.Texts(again["unchanged"])) != 2 {
		t.Errorf("the same change again = %v", again)
	}

	// both servers keep a number no dashboard allows, and Jellyfin fails on a word it does not know: each is refused here first
	refused := map[string]map[string]any{
		"takes 0 to 51, not 99":              {"Encoding.H264Crf": 99},
		"is not a setting this tool changes": {"Encoding.EncoderAppPathDisplay": "/elsewhere"},
	}
	if isJellyfin() {
		refused["is one of none, amf, qsv"] = map[string]any{"Encoding.HardwareAccelerationType": "cuda"}
	} else {
		refused["takes 0 to 1, not 2"] = map[string]any{"Encoding.HardwareAccelerationMode": 2}
	}
	for want, set := range refused {
		if msg := suite.CallErr(t, "server_config_edit", map[string]any{"set": set}); !strings.Contains(msg, want) || !strings.Contains(msg, "Nothing was changed") {
			t.Errorf("%v refused with %q, want %q", set, msg, want)
		}
	}
	if now := read(); !reflect.DeepEqual(now, after) {
		t.Error("a refused change left the settings different")
	}

	// a word, on the server that has one: how HDR is mapped
	if isJellyfin() {
		suite.PutBack(t, "server_config_edit", map[string]any{"set": map[string]any{"Encoding.TonemappingAlgorithm": before["TonemappingAlgorithm"]}})
		if word := suite.Call(t, "server_config_edit", map[string]any{"set": map[string]any{"Encoding.TonemappingAlgorithm": "hable"}}); len(acctest.RowsOf(word["changed"])) != 1 || read()["TonemappingAlgorithm"] != "hable" {
			t.Errorf("a word set = %v, and the server gives %v", word, read()["TonemappingAlgorithm"])
		}
	}
}
