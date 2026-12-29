//go:build acceptance

package tools_test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// server_notify sends Emby's administrators a notice: with no target set it says nobody was told, and once the administrator has a webhook set to
// take notices from outside, the notice arrives there with its title, text and link. Jellyfin has no call for it.
func TestANoticeReachesTheAdministrator(t *testing.T) {
	if isJellyfin() {
		if msg := suite.CallErr(t, "server_notify", map[string]any{"title": "Zzyzx notice"}); !strings.Contains(msg, "on Emby alone") {
			t.Errorf("server_notify on Jellyfin = %q", msg)
		}

		return
	}
	const host = "zzyzx-notice.test"
	admin := os.Getenv("EMBYFIN_TEST_ADMIN_ID")
	kept := "/Users/" + admin + "/TypedSettings/usernotifications"

	if out := suite.Call(t, "server_notify", map[string]any{"title": "Zzyzx nobody hears"}); !acctest.BoolOf(out["sent"]) || len(acctest.RowsOf(out["targets"])) != 0 || !strings.Contains(acctest.Str(out["note"]), "nobody was told") {
		t.Errorf("server_notify with no target = %v", out)
	}

	// the webhook plays itself: the server reaches it through the suite's proxy, which hands it here
	var mu sync.Mutex
	var got []map[string]any
	t.Cleanup(proxy.Serve(host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var notice map[string]any
		if json.Unmarshal(raw, &notice) == nil {
			mu.Lock()
			got = append(got, notice)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	})))
	// a webhook target as the server's own editor makes one: its defaults, switched on for notices from outside
	status, raw := apiAs(t, http.MethodGet, "/Notifications/Services/Defaults?UserId="+admin+"&NotifierKey=webhooknotifications", "", "", nil)
	var target map[string]any
	if err := json.Unmarshal(raw, &target); err != nil || status != http.StatusOK {
		t.Fatalf("reading a webhook target's defaults: HTTP %d: %s", status, raw)
	}
	target["FriendlyName"], target["Enabled"], target["UserId"], target["EventIds"] = "Zzyzx hook", true, admin, []string{"external.externalnotification"}
	target["Options"] = map[string]string{"Url": "http://" + host + "/hook", "EnableMultipartFormData": "false"}
	t.Cleanup(func() { _, _ = apiAs(t, http.MethodPost, kept, "", "", map[string]any{"Notifications": []any{}}) })
	if status, raw := apiAs(t, http.MethodPost, kept, "", "", map[string]any{"Notifications": []any{target}}); status/100 != 2 {
		t.Fatalf("setting the webhook target: HTTP %d: %s", status, raw)
	}

	out := suite.Call(t, "server_notify", map[string]any{"title": "Zzyzx disk nearly full", "text": "12 GB left", "link": "https://example.org/disk"})
	to := acctest.Rows(t, out["targets"], "targets")
	if !acctest.BoolOf(out["sent"]) || len(to) != 1 || acctest.Str(to[0]["name"]) != "Zzyzx hook" || acctest.Str(to[0]["service"]) != "Webhooks" || out["note"] != nil {
		t.Errorf("server_notify = %v", out)
	}
	arrived := func() map[string]any {
		mu.Lock()
		defer mu.Unlock()
		for _, n := range got {
			if n["Title"] == "Zzyzx disk nearly full" {
				return n
			}
		}

		return nil
	}
	if !acctest.Eventually(func() bool { return arrived() != nil }) {
		t.Fatalf("the notice did not reach the webhook: it got %v", got)
	}
	if n := arrived(); n["Description"] != "12 GB left" || n["Url"] != "https://example.org/disk" || n["Event"] != "external.externalnotification" {
		t.Errorf("the notice that arrived = %v", n)
	}
}
