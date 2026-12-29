//go:build acceptance

package tools_test

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// server_device_delete signs a device out: a token that read the server from it is refused after, the device is off the list, and a second device of
// the same account stays signed in. Without confirm nothing happens.
func TestADeviceIsSignedOut(t *testing.T) {
	const gone, stays = "zzyzx-forgotten", "zzyzx-kept"
	user, password := os.Getenv("EMBYFIN_TEST_USER"), os.Getenv("EMBYFIN_TEST_PASSWORD")
	token, other := signIn(t, user, password, gone), signIn(t, user, password, stays)
	reads := func(token, device string) int {
		status, _ := apiAs(t, http.MethodGet, "/Users/"+os.Getenv("EMBYFIN_TEST_USER_ID"), token, device, nil)
		return status
	}
	listed := func(name string) string {
		for _, d := range acctest.Rows(t, suite.Call(t, "server_devices", nil)["devices"], "devices") {
			if acctest.Str(d["name"]) == name {
				return acctest.Str(d["id"])
			}
		}

		return ""
	}
	t.Cleanup(func() {
		if id := listed(stays); id != "" {
			suite.Call(t, "server_device_delete", map[string]any{"device": id, "confirm": true})
		}
	})
	if reads(token, gone) != http.StatusOK || listed(gone) == "" {
		t.Fatalf("the device just signed in from reads the server with HTTP %d and is listed as %q", reads(token, gone), listed(gone))
	}

	if msg := suite.CallErr(t, "server_device_delete", map[string]any{"device": gone}); !strings.Contains(msg, "without confirm=true") || reads(token, gone) != http.StatusOK {
		t.Errorf("server_device_delete without confirm = %q, and the device then reads the server with HTTP %d", msg, reads(token, gone))
	}
	if msg := suite.CallErr(t, "server_device_delete", map[string]any{"device": "zzyzx-never-seen", "confirm": true}); !strings.Contains(msg, "lists no device") {
		t.Errorf("server_device_delete of a device nobody signed in from = %q", msg)
	}

	out := suite.Call(t, "server_device_delete", map[string]any{"device": gone, "confirm": true})
	if deleted := acctest.Object(t, out["deleted"], "deleted"); acctest.Str(deleted["name"]) != gone || acctest.Str(deleted["last_user"]) != user {
		t.Errorf("server_device_delete = %v", out)
	}
	if status := reads(token, gone); status != http.StatusUnauthorized {
		t.Errorf("the forgotten device reads the server with HTTP %d, want it refused", status)
	}
	if listed(gone) != "" || listed(stays) == "" || reads(other, stays) != http.StatusOK {
		t.Errorf("after: the forgotten device is listed as %q, the other as %q, and the other reads the server with HTTP %d", listed(gone), listed(stays), reads(other, stays))
	}
}

// server_key_create makes a key and shows it once, server_keys lists the server's keys without showing one, and server_key_revoke ends the one named:
// the key made reads the server, is revoked, and is refused. A second key under its name is refused, and so is ending the key the tools themselves
// use.
func TestAKeyIsRevoked(t *testing.T) {
	const app = "Zzyzx Key"
	created := suite.Call(t, "server_key_create", map[string]any{"app": app})
	key := acctest.Str(created["key"])
	if key == "" || acctest.Str(created["app"]) != app || acctest.Str(created["created"]) == "" {
		t.Fatalf("server_key_create answered app %q, made %q, and a key: %v", created["app"], created["created"], key != "")
	}
	t.Cleanup(func() { _, _ = apiAs(t, http.MethodDelete, "/Auth/Keys/"+key, "", "", nil) })

	if msg := suite.CallErr(t, "server_key_create", map[string]any{"app": "zzyzx KEY"}); !strings.Contains(msg, "is already named") {
		t.Errorf("a second key under the name = %q", msg)
	}
	// the name the tools' own key was made under, read from the server the way its dashboard reads it
	var all struct {
		Items []struct {
			AccessToken, AppName string
		}
	}
	if status, raw := apiAs(t, http.MethodGet, "/Auth/Keys", "", "", nil); status != http.StatusOK || json.Unmarshal(raw, &all) != nil {
		t.Fatalf("reading the keys: HTTP %d", status)
	}
	var ownApp string
	for _, k := range all.Items {
		if k.AccessToken == os.Getenv("EMBYFIN_TOKEN") {
			ownApp = k.AppName
		}
	}
	reads := func() int {
		status, _ := apiAs(t, http.MethodGet, "/System/Info", key, "zzyzx-key", nil)
		return status
	}
	if ownApp == "" || reads() != http.StatusOK {
		t.Fatalf("the tools' own key is listed %v, and the key made reads the server with HTTP %d", ownApp != "", reads())
	}

	out := suite.Call(t, "server_keys", nil)
	raw, _ := json.Marshal(out)
	own, made := 0, 0
	for _, k := range acctest.Rows(t, out["keys"], "keys") {
		if acctest.BoolOf(k["own"]) {
			own++
		}
		if acctest.Str(k["app"]) == app && acctest.Str(k["created"]) != "" {
			made++
		}
	}
	if own != 1 || made != 1 || strings.Contains(string(raw), key) || strings.Contains(string(raw), os.Getenv("EMBYFIN_TOKEN")) {
		t.Errorf("server_keys lists %d keys as the tools' own and %d made for the test, want one of each and no key shown", own, made)
	}

	if msg := suite.CallErr(t, "server_key_revoke", map[string]any{"app": ownApp, "confirm": true}); !strings.Contains(msg, "this program reads the server with") {
		t.Errorf("revoking the tools' own key = %q", msg)
	}
	if msg := suite.CallErr(t, "server_key_revoke", map[string]any{"app": app}); !strings.Contains(msg, "without confirm=true") || strings.Contains(msg, key) || reads() != http.StatusOK {
		t.Errorf("server_key_revoke without confirm = %q, and the key then reads the server with HTTP %d", msg, reads())
	}

	done := suite.Call(t, "server_key_revoke", map[string]any{"app": app, "confirm": true})
	if acctest.Str(acctest.Object(t, done["revoked"], "revoked")["app"]) != app || reads() != http.StatusUnauthorized {
		t.Errorf("server_key_revoke = %v, and the key then reads the server with HTTP %d, want it refused", done, reads())
	}
	if msg := suite.CallErr(t, "server_key_revoke", map[string]any{"app": app, "confirm": true}); !strings.Contains(msg, "has no key made under") {
		t.Errorf("revoking it again = %q", msg)
	}

	// Emby writes every header of a request for its keys into its log, the sign-in header with the caller's own key among them: a tail read right
	// after must not carry it
	tail, _ := json.Marshal(suite.Call(t, "server_log", map[string]any{"lines": 300}))
	if strings.Contains(string(tail), os.Getenv("EMBYFIN_TOKEN")) {
		t.Error("server_log shows the key the tools read the server with")
	}
	if !isJellyfin() && !strings.Contains(string(tail), "/Auth/Keys") {
		t.Error("the log's tail does not reach the requests for the keys, so it was not checked for one")
	}
}
