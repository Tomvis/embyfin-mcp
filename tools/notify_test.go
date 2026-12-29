package tools

import (
	"net/http"
	"strings"
	"testing"
)

// server_notify sends Emby's administrators a notice and says where it goes: the targets an administrator has switched on and set to take notices
// from outside. With none it says nobody was told, without a title nothing is sent, and Jellyfin has no call for it.
func TestServerNotify(t *testing.T) {
	t.Parallel()

	s := newFakeServer(t)
	s.mux.HandleFunc("GET /Users/Query", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Items": []map[string]any{
			{"Id": "u1", "Name": "root", "Policy": map[string]any{"IsAdministrator": true}},
			{"Id": "u2", "Name": "alice", "Policy": map[string]any{}},
		}, "TotalRecordCount": 2})
	})
	targets := []map[string]any{
		{"ServiceName": "Webhooks", "FriendlyName": "ntfy", "Enabled": true, "EventIds": []string{"system.serverstartup", "external.externalnotification"}},
		{"ServiceName": "Webhooks", "FriendlyName": "off", "Enabled": false, "EventIds": []string{"external.externalnotification"}},
		{"ServiceName": "Email", "FriendlyName": "starts only", "Enabled": true, "EventIds": []string{"system.serverstartup"}},
	}
	s.mux.HandleFunc("GET /Users/u1/TypedSettings/usernotifications", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"Notifications": targets})
	})
	s.mux.HandleFunc("POST /Notifications/Admin", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	cs := session(t, s, Options{EnableWrite: true})

	if msg := mustRefuse(t, cs, "server_notify", map[string]any{"title": "  "}); !strings.Contains(msg, "nothing was sent") || len(s.requests("/Notifications/Admin")) != 0 {
		t.Errorf("a notice with no title = %q", msg)
	}
	out := mustCall(t, cs, "server_notify", map[string]any{"title": "Disk nearly full", "text": "12 GB left", "link": "https://example.org/disk"})
	to := objects(t, out["targets"], "targets")
	if !boolean(t, out["sent"], "sent") || len(to) != 1 || to[0]["account"] != "root" || to[0]["name"] != "ntfy" || out["note"] != nil {
		t.Errorf("server_notify = %v", out)
	}
	sent := s.requests("/Notifications/Admin")
	if len(sent) != 1 || !strings.Contains(sent[0].Query, "Name=Disk+nearly+full") || !strings.Contains(sent[0].Query, "Description=12+GB+left") || !strings.Contains(sent[0].Query, "Url=https") {
		t.Errorf("the server was sent %v", sent)
	}

	targets = nil
	if out := mustCall(t, cs, "server_notify", map[string]any{"title": "Nobody hears this"}); !boolean(t, out["sent"], "sent") || len(objects(t, out["targets"], "targets")) != 0 || !strings.Contains(text(out["note"]), "nobody was told") {
		t.Errorf("server_notify with no target = %v", out)
	}

	jf := newFakeServer(t)
	jf.jellyfin = true
	if msg := mustRefuse(t, session(t, jf, Options{EnableWrite: true}), "server_notify", map[string]any{"title": "x"}); !strings.Contains(msg, "on Emby alone") {
		t.Errorf("server_notify on Jellyfin = %q", msg)
	}
}
