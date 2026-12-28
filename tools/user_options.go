package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// accountSettingsFor picks the accounts asked for, by name or id, each once and in the server's order; none asked for is every account.
func accountSettingsFor(all []embyfin.UserSettings, asked []string) ([]embyfin.UserSettings, error) {
	if len(asked) == 0 {
		return all, nil
	}

	picked := make([]bool, len(all))
	for _, want := range asked {
		want = strings.TrimSpace(want)
		at := slices.IndexFunc(all, func(u embyfin.UserSettings) bool { return u.ID == want || strings.EqualFold(u.Name, want) })
		if at < 0 {
			names := make([]string, 0, len(all))
			for _, u := range all {
				names = append(names, u.Name)
			}

			return nil, fmt.Errorf("no user named %q or with that id (have: %s)", want, strings.Join(names, ", "))
		}
		picked[at] = true
	}

	var accounts []embyfin.UserSettings
	for i, u := range all {
		if picked[i] {
			accounts = append(accounts, u)
		}
	}

	return accounts, nil
}

// accountOptions is every setting of an account under one name each: Policy.<Setting> for what it may do, Configuration.<Setting> for its own
// preferences.
func accountOptions(u *embyfin.UserSettings) map[string]any {
	out := make(map[string]any, len(u.Policy)+len(u.Configuration))
	for name, value := range u.Policy {
		out["Policy."+name] = value
	}
	for name, value := range u.Configuration {
		out["Configuration."+name] = value
	}

	return out
}

func registerUserOptionsTool(r *registry) {
	client := r.client

	type optionsIn struct {
		Users     []string `json:"users,omitempty"     jsonschema:"the accounts to compare, by name or id. Empty compares every account"`
		Options   []string `json:"options,omitempty"   jsonschema:"keep only the settings whose name holds one of these, case ignored: PreferenceAccess, transcoding, Policy., subtitle. Empty gives every setting"`
		Differing bool     `json:"differing,omitempty" jsonschema:"leave out the settings every account compared has alike"`
	}
	type valueRow struct {
		Value any      `json:"value"`
		Users []string `json:"users" jsonschema:"the accounts that have the setting as this value"`
	}
	type optionRow struct {
		Option string     `json:"option"           jsonschema:"the server's own name for the setting, after Policy for what an administrator lets the account do or Configuration for the account's own preferences: Policy.EnableUserPreferenceAccess"`
		Value  any        `json:"value,omitempty"  jsonschema:"what every account has the setting as"`
		Values []valueRow `json:"values,omitempty" jsonschema:"set in place of value when the accounts differ: each value with the accounts that have it, the value most accounts have first"`
		Unset  []string   `json:"unset,omitempty"  jsonschema:"with values: the accounts the server sent no value for. Emby sends an account no MaxParentalRating when nothing is hidden from it by rating"`
	}
	type optionsOut struct {
		Backend   string      `json:"backend"`
		Users     []string    `json:"users"          jsonschema:"the accounts compared"`
		Alike     int         `json:"alike"          jsonschema:"how many settings every account has alike, listed or not"`
		Differing int         `json:"differing"      jsonschema:"how many they have differently"`
		Options   []optionRow `json:"options"        jsonschema:"the settings, the ones that differ first"`
		Note      string      `json:"note,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "user_options",
		Description: "The settings the server keeps for each account, side by side, in one call: one row a setting, with the value every account has it as, or each value and the accounts that have it where they differ. It answers which accounts may do a thing - change their own password (Policy.EnableUserPreferenceAccess: see user_get's can_change_password for what it covers), download, delete, transcode, share, control other devices - how many streams each may play at once, and what each has chosen for itself. Every setting the server sends is listed, by its own name, so Emby and Jellyfin differ in what they list. Narrow a long answer with options, users or differing. One account's settings alone are in user_get.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in optionsIn) (*mcp.CallToolResult, optionsOut, error) {
		all, err := client.UserSettings(ctx)
		if err != nil {
			return nil, optionsOut{}, err
		}
		if len(all) == 0 {
			return nil, optionsOut{}, errors.New("the server has no users")
		}
		if all, err = visibleAccounts(ctx, r, all, func(u *embyfin.UserSettings) string { return u.ID }); err != nil {
			return nil, optionsOut{}, err
		}
		accounts, err := accountSettingsFor(all, in.Users)
		if err != nil {
			return nil, optionsOut{}, err
		}

		var wanted []string
		for _, w := range in.Options {
			if w = strings.ToLower(strings.TrimSpace(w)); w != "" {
				wanted = append(wanted, w)
			}
		}
		keep := func(option string) bool {
			return len(wanted) == 0 || slices.ContainsFunc(wanted, func(w string) bool { return strings.Contains(strings.ToLower(option), w) })
		}

		out := optionsOut{Backend: string(client.Backend()), Options: []optionRow{}}
		have := make([]map[string]any, 0, len(accounts))
		names := map[string]bool{}
		for i := range accounts {
			out.Users = append(out.Users, accounts[i].Name)
			have = append(have, accountOptions(&accounts[i]))
			for option := range have[i] {
				names[option] = true
			}
		}

		var alike, differing []optionRow
		for _, option := range slices.Sorted(maps.Keys(names)) {
			if !keep(option) {
				continue
			}

			// the accounts by the value each has: two values are one when the server wrote them alike
			var values []valueRow
			var unset []string
			at := map[string]int{}
			for i := range accounts {
				value, ok := have[i][option]
				if !ok {
					unset = append(unset, accounts[i].Name)

					continue
				}
				written, err := json.Marshal(value)
				if err != nil {
					return nil, optionsOut{}, fmt.Errorf("%s of %s: %w", option, accounts[i].Name, err)
				}
				if _, seen := at[string(written)]; !seen {
					at[string(written)] = len(values)
					values = append(values, valueRow{Value: value})
				}
				values[at[string(written)]].Users = append(values[at[string(written)]].Users, accounts[i].Name)
			}

			if len(values) == 1 && len(unset) == 0 {
				alike = append(alike, optionRow{Option: option, Value: values[0].Value})

				continue
			}
			slices.SortStableFunc(values, func(a, b valueRow) int { return len(b.Users) - len(a.Users) })
			differing = append(differing, optionRow{Option: option, Values: values, Unset: unset})
		}
		out.Alike, out.Differing = len(alike), len(differing)
		out.Options = append(out.Options, differing...)
		if !in.Differing {
			out.Options = append(out.Options, alike...)
		}

		switch {
		case len(alike)+len(differing) == 0 && len(wanted) > 0:
			out.Note = fmt.Sprintf("no setting's name holds any of %s: leave options empty to see every name", strings.Join(in.Options, ", "))
		case len(accounts) == 1:
			out.Note = "one account compared, so nothing differs: these are its settings"
		case in.Differing && len(differing) == 0:
			out.Note = fmt.Sprintf("the %d accounts have every one of these %d settings alike", len(accounts), len(alike))
		}

		return nil, out, nil
	})
}
