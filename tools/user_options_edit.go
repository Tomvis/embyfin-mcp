package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// elsewhere is the settings user_options_edit does not change, each with where it is changed instead: these need more than a value written over.
var elsewhere = map[string]string{
	"enableallfolders":  "which libraries an account sees is user_edit's libraries and all_libraries",
	"enabledfolders":    "which libraries an account sees is user_edit's libraries and all_libraries",
	"maxparentalrating": "a rating limit is user_edit's max_rating, by the rating's name: the two servers score a rating differently",
}

// policySetting is one setting asked for: the name as given with any Policy. in front taken off, and the value as a switch or a whole number.
type policySetting struct {
	name  string
	value any
}

// policySettingsAsked reads the settings a call asks for, sorted by name: a switch or a whole number each, by a name that is not one changed elsewhere.
func policySettingsAsked(options map[string]any) ([]policySetting, error) {
	asked := make([]policySetting, 0, len(options))
	for _, given := range slices.Sorted(maps.Keys(options)) {
		name := strings.TrimSpace(given)
		if at := strings.Index(name, "."); at >= 0 {
			if !strings.EqualFold(name[:at], "Policy") {
				return nil, fmt.Errorf("%s is not changed here: only what an administrator lets an account do is, the settings of its policy. Nothing was changed", given)
			}
			name = name[at+1:]
		}
		if name == "" {
			return nil, errors.New("a setting with no name was given. Nothing was changed")
		}
		if where, ok := elsewhere[strings.ToLower(name)]; ok {
			return nil, fmt.Errorf("%s is not changed here: %s. Nothing was changed", name, where)
		}

		switch value := options[given].(type) {
		case bool:
			asked = append(asked, policySetting{name, value})
		case float64:
			if value != math.Trunc(value) || math.Abs(value) > 1<<53 {
				return nil, fmt.Errorf("%s was given %v: a number here is a whole one. Nothing was changed", name, value)
			}
			if value < 0 && !strings.EqualFold(name, "LoginAttemptsBeforeLockout") {
				return nil, fmt.Errorf("%s was given %v: a limit is never less than 0, which lifts it. Nothing was changed", name, value)
			}
			asked = append(asked, policySetting{name, int64(value)})
		default:
			return nil, fmt.Errorf("%s was given %v: a setting here is true, false or a whole number. Nothing was changed", name, options[given])
		}
	}

	return asked, nil
}

// heldAs finds a setting in an account's policy whatever the case it was asked in, and says whether what is asked is the kind of value it holds.
func heldAs(policy map[string]any, asked policySetting) (name string, held any, err error) {
	for own, value := range policy {
		if !strings.EqualFold(own, asked.name) {
			continue
		}

		_, wantSwitch := asked.value.(bool)
		_, isSwitch := value.(bool)
		_, isNumber := value.(json.Number)
		if (wantSwitch && !isSwitch) || (!wantSwitch && !isNumber) {
			return "", nil, fmt.Errorf("%s is %v and was given %v, which is not the same kind of value", own, value, asked.value)
		}

		return own, value, nil
	}

	// the switches and numbers it does hold, since a session with this tool may have no other that lists them
	var names []string
	for own, value := range policy {
		_, isSwitch := value.(bool)
		_, isNumber := value.(json.Number)
		if (isSwitch || isNumber) && elsewhere[strings.ToLower(own)] == "" {
			names = append(names, own)
		}
	}
	slices.Sort(names)

	return "", nil, fmt.Errorf("has no setting named %s: this server keeps %s", asked.name, strings.Join(names, ", "))
}

func registerUserOptionsEditTool(r *registry) {
	client := r.client

	type editIn struct {
		Users        []string       `json:"users"                   jsonschema:"the accounts to change, by name or id: one or many, and never every account by leaving it empty"`
		Options      map[string]any `json:"options"                 jsonschema:"the settings to change and what to make each: the server's own name for it, with or without Policy. in front, and true, false or a whole number. EnableSubtitleDownloading false, SimultaneousStreamLimit 2"`
		ConfirmAdmin bool           `json:"confirm_admin,omitempty" jsonschema:"must be true to make IsAdministrator true"`
	}
	type changeRow struct {
		Option string `json:"option"`
		Was    any    `json:"was"`
		Now    any    `json:"now"    jsonschema:"as the server holds it, read again after the change"`
	}
	type changedAccount struct {
		Name      string      `json:"name"`
		ID        string      `json:"id"`
		Changed   []changeRow `json:"changed"`
		Unchanged []string    `json:"unchanged,omitempty" jsonschema:"the settings it already had as asked, which were not sent"`
	}
	type editOut struct {
		Backend  string           `json:"backend"`
		Accounts []changedAccount `json:"accounts"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "user_options_edit",
		Description: "Change what one or many accounts may do, a setting at a time by the server's own name for it: EnableSubtitleDownloading, EnableLiveTvManagement, IsHidden, SimultaneousStreamLimit. Every account named is given every setting named, each true, false or a whole number; the answer holds each account with what changed, as it was and as the server holds it after, and what it already had as asked. Everything is checked before anything is sent: an account that is not there, a name the account's policy does not hold (Emby and Jellyfin keep different ones, and neither says when it ignores a name), or a value of another kind, and nothing is changed. Making an administrator needs confirm_admin=true; the server is never left with no administrator that can sign in, and an administrator is never switched off, which both servers refuse. Libraries and a rating limit are user_edit's, as is a password. A change that fails part way says which accounts were changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in editIn) (*mcp.CallToolResult, editOut, error) {
		if len(in.Users) == 0 {
			return nil, editOut{}, errors.New("users is required: the accounts to change, by name or id. Nothing was changed")
		}
		if len(in.Options) == 0 {
			return nil, editOut{}, errors.New("options is required: the settings to change and what to make each. Nothing was changed")
		}
		asked, err := policySettingsAsked(in.Options)
		if err != nil {
			return nil, editOut{}, err
		}

		all, err := client.UserSettings(ctx)
		if err != nil {
			return nil, editOut{}, fmt.Errorf("could not read the accounts, so nothing was changed: %w", err)
		}
		accounts, err := accountSettingsFor(all, in.Users)
		if err != nil {
			return nil, editOut{}, fmt.Errorf("%w. Nothing was changed", err)
		}

		// what each account is sent, by the name its own policy has the setting under, and what it already has as asked
		send := make([]map[string]any, len(accounts))
		out := editOut{Backend: string(client.Backend()), Accounts: make([]changedAccount, len(accounts))}
		for i := range accounts {
			send[i] = map[string]any{}
			out.Accounts[i] = changedAccount{Name: accounts[i].Name, ID: accounts[i].ID, Changed: []changeRow{}}
			for _, want := range asked {
				name, held, err := heldAs(accounts[i].Policy, want)
				if err != nil {
					return nil, editOut{}, fmt.Errorf("%s: %w. Nothing was changed", accounts[i].Name, err)
				}
				if fmt.Sprint(held) == fmt.Sprint(want.value) {
					out.Accounts[i].Unchanged = append(out.Accounts[i].Unchanged, name)

					continue
				}
				send[i][name] = want.value
			}
		}

		if err := administratorsStay(all, accounts, send, in.ConfirmAdmin); err != nil {
			return nil, editOut{}, err
		}

		var done []string
		for i := range accounts {
			if len(send[i]) == 0 {
				continue
			}

			was, now, err := client.SetUserSettings(ctx, accounts[i].ID, send[i])
			if err != nil {
				if len(done) > 0 {
					return nil, editOut{}, fmt.Errorf("%s were changed, and %s was not, nor any account after it: %w", strings.Join(done, ", "), accounts[i].Name, err)
				}

				return nil, editOut{}, fmt.Errorf("%s: %w", accounts[i].Name, err)
			}
			for _, name := range slices.Sorted(maps.Keys(send[i])) {
				out.Accounts[i].Changed = append(out.Accounts[i].Changed, changeRow{Option: name, Was: was[name], Now: now[name]})
			}
			done = append(done, accounts[i].Name)
		}

		return nil, out, nil
	})
}

// administratorsStay refuses, before anything is sent, what would lock the server: an administrator made without confirm, an administrator switched
// off, and the last administrator that can sign in unmade. all is every account, and send what each of accounts is about to be sent.
func administratorsStay(all, accounts []embyfin.UserSettings, send []map[string]any, confirmed bool) error {
	is := func(policy map[string]any, name string) bool {
		on, ok := policy[name].(bool)

		return ok && on
	}
	after := func(u *embyfin.UserSettings, name string) bool {
		at := slices.IndexFunc(accounts, func(a embyfin.UserSettings) bool { return a.ID == u.ID })
		if at >= 0 {
			if on, changing := send[at][name].(bool); changing {
				return on
			}
		}

		return is(u.Policy, name)
	}

	touched := false
	for i := range accounts {
		admin, changingAdmin := send[i]["IsAdministrator"].(bool)
		off, changingOff := send[i]["IsDisabled"].(bool)
		touched = touched || changingAdmin || changingOff

		switch {
		case changingAdmin && admin && !confirmed:
			return fmt.Errorf("refusing to make %s an administrator without confirm_admin=true: nothing was changed. An administrator can change every setting, read and remove every account, and delete media", accounts[i].Name)
		case changingOff && off && is(accounts[i].Policy, "IsAdministrator"):
			return fmt.Errorf("%s is an administrator, and both servers refuse to switch one off, going by the account as it stands: make IsAdministrator false in a call of its own first. Nothing was changed", accounts[i].Name)
		}
	}
	if !touched {
		return nil
	}

	for i := range all {
		if after(&all[i], "IsAdministrator") && !after(&all[i], "IsDisabled") {
			return nil
		}
	}

	return errors.New("that would leave the server with no administrator that can sign in, and nobody able to run it. Nothing was changed")
}
