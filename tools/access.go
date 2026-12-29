package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
)

// keyRow is one API key as an answer shows it: what it was made for and when, and never the key.
type keyRow struct {
	App      string `json:"app"                 jsonschema:"the name the key was made under"`
	Created  string `json:"created,omitempty"   jsonschema:"when it was made, which tells two keys of one app apart"`
	LastUsed string `json:"last_used,omitempty" jsonschema:"when it last read the server, on Emby"`
	Own      bool   `json:"own,omitempty"       jsonschema:"true on the key this program reads the server with"`
}

func keyRowOf(k *embyfin.Key) keyRow {
	return keyRow{App: k.App, Created: k.Created, LastUsed: k.LastUsed, Own: k.Own}
}

// deviceOut is one device the server remembers.
type deviceOut struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	App          string `json:"app"`
	LastUser     string `json:"last_user,omitempty"`
	LastActivity string `json:"last_activity,omitempty"`
}

func deviceRow(d *embyfin.Device) deviceOut {
	return deviceOut{ID: d.ID, Name: d.Name, App: strings.TrimSpace(d.AppName + " " + d.AppVersion), LastUser: d.LastUserName, LastActivity: d.DateLastActivity}
}

// registerAccessTools adds the tools for who may reach the server without signing in as someone: its API keys, and the devices it remembers.
func registerAccessTools(r *registry) {
	client := r.client

	type keysOut struct {
		Keys []keyRow `json:"keys"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_keys",
		Description: "The API keys the server has handed out: the name each was made under, when, and on Emby when it last read the server. A key opens the whole server to whoever holds it, so the keys themselves are never shown. own marks the one this program uses. server_key_revoke ends one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, keysOut, error) {
		keys, err := client.Keys(ctx)
		if err != nil {
			return nil, keysOut{}, err
		}

		out := keysOut{Keys: make([]keyRow, 0, len(keys))}
		for i := range keys {
			out.Keys = append(out.Keys, keyRowOf(&keys[i]))
		}

		return nil, out, nil
	})

	type createIn struct {
		App string `json:"app" jsonschema:"the name to make the key under: what will use it, such as a program's name"`
	}
	type createOut struct {
		App     string `json:"app"`
		Created string `json:"created,omitempty"`
		Key     string `json:"key"               jsonschema:"the key itself, shown this once: server_keys never shows it"`
		Note    string `json:"note"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "server_key_create",
		Description: "Make an API key under a name, and show it. A key opens the whole server to whoever holds it, as an administrator and with no sign-in, until it is ended: the answer is the one place this program shows one, so hand it to what will use it and keep it out of anything shared. A name a key already has is refused, so each key can be told from the others and ended by its name with server_key_revoke.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, createOut, error) {
		app := strings.TrimSpace(in.App)
		if app == "" {
			return nil, createOut{}, errors.New("give the name to make the key under: nothing was changed")
		}
		keys, err := client.Keys(ctx)
		if err != nil {
			return nil, createOut{}, err
		}
		if at := slices.IndexFunc(keys, func(k embyfin.Key) bool { return strings.EqualFold(k.App, app) }); at >= 0 {
			return nil, createOut{}, fmt.Errorf("a key made %s is already named %q: give this one another name, or end that one with server_key_revoke. Nothing was changed", keys[at].Created, keys[at].App)
		}

		key, err := client.CreateKey(ctx, app)
		if err != nil {
			return nil, createOut{}, fmt.Errorf("the key was not made: %w", err)
		}

		return nil, createOut{App: key.App, Created: key.Created, Key: key.Token, Note: "the key is not shown again: server_keys lists it by name, and server_key_revoke ends it"}, nil
	})

	type revokeIn struct {
		App     string `json:"app"               jsonschema:"the name the key was made under, as server_keys lists it"`
		Created string `json:"created,omitempty" jsonschema:"when it was made, as server_keys lists it: needed only when two keys share the name"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true to revoke; without it the call says which key it would end"`
	}
	type revokeOut struct {
		Revoked keyRow `json:"revoked" jsonschema:"the key that was ended, which the server no longer lists"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "server_key_revoke",
		Description: "End one API key, which cannot be undone: whatever reads the server with it is refused from then on, and a new key has to be made and given to it. The key is named by the app it was made under, and by when it was made if two share the name. The key this program itself uses is refused. Without confirm=true the call says which key it would end and changes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in revokeIn) (*mcp.CallToolResult, revokeOut, error) {
		app, created := strings.TrimSpace(in.App), strings.TrimSpace(in.Created)
		if app == "" {
			return nil, revokeOut{}, errors.New("give the app the key was made under, as server_keys lists it: nothing was changed")
		}
		keys, err := client.Keys(ctx)
		if err != nil {
			return nil, revokeOut{}, err
		}
		var named []embyfin.Key
		for i := range keys {
			if strings.EqualFold(keys[i].App, app) && (created == "" || keys[i].Created == created) {
				named = append(named, keys[i])
			}
		}
		switch {
		case len(named) == 0:
			return nil, revokeOut{}, fmt.Errorf("the server has no key made under %q%s: server_keys lists them. Nothing was changed", app, map[bool]string{true: " at " + created}[created != ""])
		case len(named) > 1:
			made := make([]string, 0, len(named))
			for i := range named {
				made = append(made, named[i].Created)
			}

			return nil, revokeOut{}, fmt.Errorf("%d keys were made under %q, at %s: give created to say which. Nothing was changed", len(named), app, strings.Join(made, ", "))
		}
		key := named[0]
		if key.Own {
			return nil, revokeOut{}, fmt.Errorf("the key made under %q is the one this program reads the server with, and ending it would cut this program off: nothing was changed. Revoke it in the server's dashboard", key.App)
		}
		if !in.Confirm {
			return nil, revokeOut{}, fmt.Errorf("refusing to revoke the key made under %q at %s without confirm=true: nothing was changed. It would delete the key, which cannot be undone, and whatever uses it is refused from then on", key.App, key.Created)
		}

		if err := client.RevokeKey(ctx, key.Token); err != nil {
			return nil, revokeOut{}, err
		}
		// both servers answer yes whatever they did
		after, err := client.Keys(ctx)
		if err != nil {
			return nil, revokeOut{}, fmt.Errorf("the key was sent to be revoked, and the keys could not be read after: %w", err)
		}
		if slices.ContainsFunc(after, func(k embyfin.Key) bool { return k.Token == key.Token }) {
			return nil, revokeOut{}, fmt.Errorf("the server answered yes, and still lists the key made under %q at %s", key.App, key.Created)
		}

		return nil, revokeOut{Revoked: keyRowOf(&key)}, nil
	})

	type forgetIn struct {
		Device  string `json:"device"            jsonschema:"the device's id, or its name when one device alone has it, as server_devices lists them"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true to forget it; without it the call says which device it would sign out"`
	}
	type forgetOut struct {
		Deleted deviceOut `json:"deleted" jsonschema:"the device the server no longer lists"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "server_device_delete",
		Description: "Sign a device out and take it off the server's list: whoever was signed in from it is refused from then on and has to sign in again, which lists the device again. The account's other devices stay signed in, and nothing of the account changes - to keep someone out, change the password or switch the account off with user_edit first. This is the only way to sign out someone else's device: neither server lets one account end another's session. The device Emby files its API keys under, when it lists one, is refused. Without confirm=true the call says which device it would sign out and changes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in forgetIn) (*mcp.CallToolResult, forgetOut, error) {
		want := strings.TrimSpace(in.Device)
		if want == "" {
			return nil, forgetOut{}, errors.New("give the device's id or name, as server_devices lists them: nothing was changed")
		}
		devices, err := client.Devices(ctx)
		if err != nil {
			return nil, forgetOut{}, err
		}
		named := slices.DeleteFunc(slices.Clone(devices), func(d embyfin.Device) bool { return d.ID != want })
		if len(named) == 0 {
			named = slices.DeleteFunc(slices.Clone(devices), func(d embyfin.Device) bool { return !strings.EqualFold(d.Name, want) })
		}
		switch {
		case len(named) == 0:
			return nil, forgetOut{}, fmt.Errorf("the server lists no device with the id or name %q: server_devices lists them. Nothing was changed", want)
		case len(named) > 1:
			ids := make([]string, 0, len(named))
			for i := range named {
				ids = append(ids, fmt.Sprintf("%s (%s, last used by %s)", named[i].ID, named[i].AppName, named[i].LastUserName))
			}

			return nil, forgetOut{}, fmt.Errorf("%d devices are named %q: give the id of one - %s. Nothing was changed", len(named), want, strings.Join(ids, "; "))
		}
		device := named[0]

		keys, err := client.Keys(ctx)
		if err != nil {
			return nil, forgetOut{}, err
		}
		if slices.ContainsFunc(keys, func(k embyfin.Key) bool { return k.DeviceID != "" && k.DeviceID == device.ID }) {
			return nil, forgetOut{}, fmt.Errorf("%s (id %s) is the device the server files its API keys under, this program's among them: nothing was changed. End a key with server_key_revoke", device.Name, device.ID)
		}
		if !in.Confirm {
			return nil, forgetOut{}, fmt.Errorf("refusing to forget %s (id %s, %s, last used by %s) without confirm=true: nothing was changed. It would delete the device from the server's list and sign out whoever is signed in from it", device.Name, device.ID, device.AppName, device.LastUserName)
		}

		if err := client.ForgetDevice(ctx, device.ID); err != nil {
			return nil, forgetOut{}, err
		}
		// Emby answers yes whatever it did
		after, err := client.Devices(ctx)
		if err != nil {
			return nil, forgetOut{}, fmt.Errorf("the device was sent to be forgotten, and the devices could not be read after: %w", err)
		}
		if slices.ContainsFunc(after, func(d embyfin.Device) bool { return d.ID == device.ID }) {
			return nil, forgetOut{}, fmt.Errorf("the server answered yes, and still lists %s (id %s)", device.Name, device.ID)
		}

		return nil, forgetOut{Deleted: deviceRow(&device)}, nil
	})
}
