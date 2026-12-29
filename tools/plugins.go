package tools

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/katbyte/embyfin-mcp/lib/serverlog"
	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/katbyte/go-kt/httpc"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/outside"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// catalogueShown is how many plugins plugin_catalog lists when not told, and versionsShown how many versions of one
	catalogueShown = 50
	versionsShown  = 15
	// settingHidden stands for the value of a plugin setting whose name reads as a credential's
	settingHidden = "(hidden)"
	// installChecks is how many times plugin_install looks for the plugin to land before it answers, and restartChecks how many times server_restart
	// looks for the server to go and to come back, each a settle interval apart
	installChecks = 40
	restartChecks = 480
	// installLogLines is how much of the server's log is read for an install it gave up on
	installLogLines = 400
	// pluginAwaitsRestart is the status Jellyfin gives a plugin whose change waits for the server to start again
	pluginAwaitsRestart = "Restart"
)

// pluginSecret says whether a plugin's setting holds a credential, by its name: a plugin keeps its passwords, keys and pins among its settings, and
// names them its own way.
func pluginSecret(name string) bool {
	if at := strings.LastIndex(name, "."); at >= 0 {
		name = name[at+1:]
	}
	lower := strings.ToLower(name)

	return httpc.SecretName(name) || slices.ContainsFunc([]string{"key", "pin", "pwd", "auth", "credential", "credentials"}, func(end string) bool { return strings.HasSuffix(lower, end) })
}

// pluginSettings is a plugin's settings as they are answered: a value whose name reads as a credential's is hidden, and an address loses its sign-in
// and its query. hidden names what was hidden, by the way to it.
func pluginSettings(doc map[string]any) (shown map[string]any, hidden []string) {
	var blank func(name string, v any) any
	blank = func(name string, v any) any {
		switch val := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(val))
			for k, inner := range val {
				out[k] = blank(name+"."+k, inner)
			}

			return out
		case []any:
			out := make([]any, len(val))
			for i, inner := range val {
				out[i] = blank(name, inner)
			}

			return out
		}

		if pluginSecret(name) {
			if v == nil || v == "" {
				return v
			}
			if !slices.Contains(hidden, name) {
				hidden = append(hidden, name)
			}

			return settingHidden
		}
		if text, ok := v.(string); ok {
			return outside.BlankAddresses(text)
		}

		return v
	}

	shown = make(map[string]any, len(doc))
	for k, v := range doc {
		shown[k] = blank(k, v)
	}
	slices.Sort(hidden)

	return shown, hidden
}

// settingKind names what kind of value a setting holds, as a person would say it.
func settingKind(v any) string {
	switch v.(type) {
	case nil:
		return "nothing"
	case bool:
		return "a switch (true or false)"
	case string:
		return "text"
	case []any:
		return "a list"
	case map[string]any:
		return "a group of settings"
	default:
		return "a number"
	}
}

// refuseInstall is why a plugin is not installed: it has the server run code from outside, which needs --enable-delete as running a task does.
func (r *registry) refuseInstall() error {
	if r.opts.EnableDelete {
		return nil
	}

	return errors.New("refusing to install a plugin without --enable-delete: a plugin is code from outside that the server downloads and runs inside itself, with everything the server can reach. Nothing was installed; embyfin-mcp started with --enable-delete installs it")
}

func registerPluginTools(r *registry) {
	registerPluginCatalog(r)
	registerPluginSettings(r)
	registerPluginInstall(r)
	registerPluginSwitch(r)
	registerPluginUninstall(r)
	registerServerRestart(r)
	registerServerShutdown(r)
}

func registerPluginCatalog(r *registry) {
	client := r.client

	type catalogIn struct {
		Search string `json:"search,omitempty" jsonschema:"only plugins with this text in their name, category or description, whatever its case"`
		Only   string `json:"only,omitempty"   jsonschema:"installed (the plugins this server has), updates (those of them the catalogue has a newer version of) or not_installed; left out, all of them"`
		Plugin string `json:"plugin,omitempty" jsonschema:"one plugin by name or id, answered with the versions the catalogue has of it"`
		Limit  int    `json:"limit,omitempty"  jsonschema:"maximum plugins listed, default 50"`
	}
	type versionRow struct {
		Version  string `json:"version"`
		Class    string `json:"class,omitempty"    jsonschema:"Emby: Release, Beta or Dev"`
		Needs    string `json:"needs,omitempty"    jsonschema:"the oldest server the version runs on, as the catalogue says it"`
		Released string `json:"released,omitempty"`
		Notes    string `json:"notes,omitempty"`
	}
	type packageRow struct {
		Name        string       `json:"name"`
		ID          string       `json:"id"`
		Category    string       `json:"category,omitempty"`
		Description string       `json:"description,omitempty"`
		Owner       string       `json:"owner,omitempty"`
		Premium     bool         `json:"premium,omitempty"     jsonschema:"Emby: the plugin works only with Emby Premiere"`
		Repository  string       `json:"repository,omitempty"  jsonschema:"Jellyfin: the catalogue the newest version comes from, of the ones the server reads"`
		Installed   string       `json:"installed,omitempty"   jsonschema:"the version this server has, when it has the plugin"`
		Newest      string       `json:"newest,omitempty"      jsonschema:"the newest finished version this server can run, which plugin_install installs when not told another"`
		Released    string       `json:"released,omitempty"    jsonschema:"when that version came out"`
		Update      bool         `json:"update,omitempty"      jsonschema:"newest is newer than installed"`
		Versions    []versionRow `json:"versions,omitempty"    jsonschema:"with plugin: the versions the catalogue has, newest first, up to 15"`
	}
	type catalogOut struct {
		Backend       string       `json:"backend"`
		ServerVersion string       `json:"server_version"`
		Total         int          `json:"total"                 jsonschema:"plugins the catalogue offers for this server"`
		Matched       int          `json:"matched"               jsonschema:"of those, the ones search, only and plugin leave"`
		Plugins       []packageRow `json:"plugins"               jsonschema:"by name, up to limit"`
		NotOffered    []string     `json:"not_offered,omitempty" jsonschema:"installed plugins the catalogue does not list: ones that came with the server, were put in by hand, or were withdrawn. No update for them can be seen or installed from here"`
		Note          string       `json:"note,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "plugin_catalog",
		Description: "What plugins the server's catalogue offers, and which of the installed ones it has a newer version of: each plugin's name, category, what it says it does, the version this server has and the newest finished one it can run. The server fetches the catalogue from outside as it answers, so it needs to reach it: Emby's own, and on Jellyfin each catalogue the server is set to read. only=updates is the short way to see what is out of date; plugin names one and lists its versions, to install one that is not the newest. server_plugins lists what is installed, the catalogue or not; plugin_install installs or updates one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in catalogIn) (*mcp.CallToolResult, catalogOut, error) {
		if !slices.Contains([]string{"", "installed", "updates", "not_installed"}, in.Only) {
			return nil, catalogOut{}, fmt.Errorf("only is installed, updates or not_installed, not %q", in.Only)
		}
		limit := in.Limit
		if limit <= 0 {
			limit = catalogueShown
		}

		info, err := client.SystemInfo(ctx)
		if err != nil {
			return nil, catalogOut{}, err
		}
		packages, err := client.Packages(ctx)
		if err != nil {
			return nil, catalogOut{}, fmt.Errorf("the server could not give its plugin catalogue, which it fetches from outside: %w", err)
		}
		plugins, err := client.Plugins(ctx)
		if err != nil {
			return nil, catalogOut{}, err
		}

		out := catalogOut{Backend: string(client.Backend()), ServerVersion: info.Version, Total: len(packages), Plugins: []packageRow{}}
		for i := range packages {
			p := &packages[i]
			row := packageRow{Name: p.Name, ID: p.ID, Category: p.Category, Description: p.Description, Owner: p.Owner, Premium: p.Premium}
			if have := embyfin.CurrentPlugin(plugins, func(have *embyfin.Plugin) bool { return embyfin.SamePlugin(have.ID, p.ID) }); have != nil {
				row.Installed = have.Version
			}
			if newest := p.Newest(info.Version); newest != nil {
				row.Newest, row.Released, row.Repository = newest.Version, newest.Released, newest.Repository
				row.Update = row.Installed != "" && embyfin.CompareVersions(newest.Version, row.Installed) > 0
			}

			switch {
			case in.Plugin != "" && !strings.EqualFold(p.Name, in.Plugin) && !embyfin.SamePlugin(p.ID, in.Plugin):
				continue
			case in.Only == "installed" && row.Installed == "", in.Only == "not_installed" && row.Installed != "", in.Only == "updates" && !row.Update:
				continue
			case in.Search != "" && !containsFold(p.Name+"\n"+p.Category+"\n"+p.Description, in.Search):
				continue
			}

			if in.Plugin != "" {
				for _, v := range p.Versions[:min(len(p.Versions), versionsShown)] {
					row.Versions = append(row.Versions, versionRow{Version: v.Version, Class: v.Class, Needs: v.Needs, Released: v.Released, Notes: v.Notes})
				}
			}
			out.Matched++
			if len(out.Plugins) < limit {
				out.Plugins = append(out.Plugins, row)
			}
		}
		for _, have := range plugins {
			if !slices.ContainsFunc(packages, func(p embyfin.Package) bool { return embyfin.SamePlugin(p.ID, have.ID) }) {
				out.NotOffered = append(out.NotOffered, have.Name)
			}
		}
		slices.Sort(out.NotOffered)
		out.NotOffered = slices.Compact(out.NotOffered)

		switch {
		case in.Plugin != "" && out.Matched == 0:
			return nil, catalogOut{}, fmt.Errorf("the server's catalogue has no plugin named %q, of the %d it offers: search finds one by part of its name", in.Plugin, out.Total)
		case out.Matched > len(out.Plugins):
			out.Note = fmt.Sprintf("%d of %d shown: narrow with search or only, or raise limit", len(out.Plugins), out.Matched)
		}

		return nil, out, nil
	})
}

// containsFold reports whether text holds part, whatever the case of either.
func containsFold(text, part string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(part))
}

func registerPluginSettings(r *registry) {
	client := r.client

	type configIn struct {
		Plugin string `json:"plugin" jsonschema:"an installed plugin, by name (case-insensitive) or id, from server_plugins"`
	}
	type configOut struct {
		Plugin   string         `json:"plugin"`
		Version  string         `json:"version"`
		Settings map[string]any `json:"settings"         jsonschema:"every setting by the plugin's own name, as the server holds it"`
		Hidden   []string       `json:"hidden,omitempty" jsonschema:"the settings given as (hidden) because their names read as a password, key, token or pin: they are set, and what to is not said"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "plugin_config",
		Description: "One installed plugin's settings, each by the plugin's own name. A setting whose name reads as a password, key, token or pin is given as (hidden), and an address loses its sign-in and query: a plugin keeps its credentials among its settings. Only a plugin that keeps a settings file with the server can be read (server_plugins says which, as has_settings): one that keeps its settings its own way, as many of Emby's do, is refused by name. plugin_config_edit changes a setting.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in configIn) (*mcp.CallToolResult, configOut, error) {
		p, err := client.FindPlugin(ctx, in.Plugin)
		if err != nil {
			return nil, configOut{}, err
		}
		doc, err := client.PluginConfig(ctx, p)
		if err != nil {
			return nil, configOut{}, noSettings(p, err)
		}
		shown, hidden := pluginSettings(doc)

		return nil, configOut{Plugin: p.Name, Version: p.Version, Settings: shown, Hidden: hidden}, nil
	})

	type editIn struct {
		Plugin string         `json:"plugin" jsonschema:"an installed plugin, by name (case-insensitive) or id"`
		Set    map[string]any `json:"set"    jsonschema:"the settings to change and what to, each by its name as plugin_config gives it (Group.Setting for one inside a group), with a value of the kind it holds now: a switch as true or false, a number, text, or a list given whole. Settings not named are left exactly as they are"`
	}
	type settingChange struct {
		Setting string `json:"setting"`
		Before  any    `json:"before"`
		After   any    `json:"after"   jsonschema:"as the server gives it after the change"`
	}
	type editOut struct {
		Plugin         string          `json:"plugin"`
		Changed        []settingChange `json:"changed"`
		Unchanged      []string        `json:"unchanged"       jsonschema:"settings that already had the value asked for"`
		PendingRestart bool            `json:"pending_restart" jsonschema:"the server says a change is waiting for it to be restarted"`
		Note           string          `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "plugin_config_edit",
		Description: "Change settings of one installed plugin. Each setting named has to be one the plugin has now, and its new value of the kind it holds now, or the call is refused and nothing is sent: a mistyped name does not become a new setting. The plugin's settings are read whole, changed and sent back whole, every other setting exactly as the server gave it, and the answer gives each changed setting before and after, read back from the server; one whose name reads as a credential's is given as (hidden) both times. What a setting does is the plugin's own, and nothing here checks that a value makes sense to it: a wrong one can stop the plugin working until it is put back. Some plugins read their settings only when the server starts.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in editIn) (*mcp.CallToolResult, editOut, error) {
		if len(in.Set) == 0 {
			return nil, editOut{}, errors.New("set is what to change: name at least one setting, as plugin_config gives them. Nothing was changed")
		}
		p, err := client.FindPlugin(ctx, in.Plugin)
		if err != nil {
			return nil, editOut{}, err
		}
		names := slices.Sorted(maps.Keys(in.Set))

		before, after, err := client.EditPluginConfig(ctx, p, func(doc map[string]any) error {
			changed := false
			for _, name := range names {
				holder, key, found := configAt(doc, name)
				if !found {
					return fmt.Errorf("%s has no setting named %s, so nothing was changed: plugin_config lists the ones it has", p.Name, name)
				}
				if was, want := settingKind(holder[key]), settingKind(in.Set[name]); holder[key] != nil && was != want {
					return fmt.Errorf("%s holds %s and was given %s, so nothing was changed", name, was, want)
				}
				if !sameSetting(holder[key], in.Set[name]) {
					holder[key], changed = in.Set[name], true
				}
			}
			// nothing to change is nothing to send
			if !changed {
				return embyfin.ErrConfigUnchanged
			}

			return nil
		})
		if err != nil {
			return nil, editOut{}, noSettings(p, err)
		}

		out := editOut{Plugin: p.Name, Changed: []settingChange{}, Unchanged: []string{}}
		for _, name := range names {
			wasIn, wasKey, _ := configAt(before, name)
			nowIn, nowKey, found := configAt(after, name)
			if !found || !sameSetting(nowIn[nowKey], in.Set[name]) {
				return nil, editOut{}, fmt.Errorf("the server took the change, and read back %s is not what was asked for: plugin_config shows what %s holds now", name, p.Name)
			}
			if sameSetting(wasIn[wasKey], nowIn[nowKey]) {
				out.Unchanged = append(out.Unchanged, name)

				continue
			}

			change := settingChange{Setting: name, Before: wasIn[wasKey], After: nowIn[nowKey]}
			if pluginSecret(name) {
				change.Before, change.After = settingHidden, settingHidden
			}
			out.Changed = append(out.Changed, change)
		}
		if info, err := client.SystemInfo(ctx); err == nil {
			out.PendingRestart = info.HasPendingRestart
		}
		if len(out.Changed) == 0 {
			out.Note = "every setting named already had the value asked for"
		}

		return nil, out, nil
	})
}

// noSettings says, for a plugin that keeps no settings the server hands out, what that means; any other error is given as it is.
func noSettings(p *embyfin.Plugin, err error) error {
	if !errors.Is(err, embyfin.ErrNoPluginSettings) {
		return err
	}

	return fmt.Errorf("%s keeps no settings file with the server, so its settings cannot be read or changed here: it has none, or keeps them its own way and they are changed in the server's dashboard", p.Name)
}

// failedInstall is the newest install the server's own log says failed: the line that says so, which carries its time, and the reason under it. Only
// the log tells: a server takes an install, fails it in the background and says nothing anywhere else. Both are "" when the log has none.
func (r *registry) failedInstall(ctx context.Context) (line, reason string) {
	files, err := r.client.LogFiles(ctx)
	if err != nil || len(files) == 0 {
		return "", ""
	}
	name, _ := serverLog(files)
	tail, err := r.client.LogTail(ctx, name, installLogLines)
	if err != nil {
		return "", ""
	}

	lines := strings.Split(tail, "\n")
	at := -1
	for i := range lines {
		if strings.Contains(lines[i], "Package installation failed") {
			at = i
		}
	}
	if at < 0 {
		return "", ""
	}

	for _, next := range lines[at+1 : min(len(lines), at+15)] {
		if _, why, found := strings.CutLast(next, "Exception: "); found {
			return serverlog.Clean(strings.TrimSpace(lines[at])), serverlog.Clean(strings.TrimSpace(why))
		}
	}

	return strings.TrimSpace(lines[at]), "its log does not say why"
}

func registerPluginInstall(r *registry) {
	client := r.client

	type installIn struct {
		Plugin  string `json:"plugin"            jsonschema:"a plugin the catalogue offers, by name (case-insensitive) or id, from plugin_catalog"`
		Version string `json:"version,omitempty" jsonschema:"the version to install, as plugin_catalog lists it; left out, the newest finished version this server can run"`
	}
	type installOut struct {
		Installed      string   `json:"installed"`
		ID             string   `json:"id"`
		Version        string   `json:"version"`
		Was            string   `json:"was,omitempty"     jsonschema:"the version the server had before, when it had the plugin"`
		Removed        []string `json:"removed,omitempty" jsonschema:"Jellyfin, on a move to an older version: the newer versions taken out, which it would otherwise keep and list as broken"`
		Class          string   `json:"class,omitempty"   jsonschema:"Emby: Release, Beta or Dev"`
		Premium        bool     `json:"premium,omitempty" jsonschema:"Emby: the plugin works only with Emby Premiere"`
		Landed         bool     `json:"landed"            jsonschema:"the server was seen to have it before this answered: it lists the version, or says a change is waiting for a restart where it said none before"`
		PendingRestart bool     `json:"pending_restart"   jsonschema:"the server says a change is waiting for it to be restarted"`
		Note           string   `json:"note"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "plugin_install",
		Description: "Install a plugin from the server's catalogue, or move an installed one to another version, newer or older. The server downloads it from outside and runs it inside itself from its next start (server_restart), with everything the server can reach: its library, its accounts and its files. It needs --enable-delete. Left without a version it takes the newest finished one this server can run; a beta or an older one is installed only by naming it (plugin_catalog with plugin lists them). A plugin the catalogue does not offer, a version it does not list, and the version already installed are refused before anything is sent. The server installs in the background: the answer says whether it was seen to land, and what version was there before, which is what to install to go back. On a move to an older version Jellyfin's copy of the newer one is taken out, or it would stay listed as broken. An install the server's log says it gave up on is an error, with the log's reason.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in installIn) (*mcp.CallToolResult, installOut, error) {
		if err := r.refuseInstall(); err != nil {
			return nil, installOut{}, err
		}
		info, err := client.SystemInfo(ctx)
		if err != nil {
			return nil, installOut{}, err
		}
		pkg, err := client.FindPackage(ctx, in.Plugin)
		if err != nil {
			return nil, installOut{}, err
		}

		version := pkg.Newest(info.Version)
		if in.Version != "" {
			at := slices.IndexFunc(pkg.Versions, func(v embyfin.PackageVersion) bool { return v.Version == in.Version })
			if at < 0 {
				return nil, installOut{}, fmt.Errorf("the catalogue has no version %s of %s: plugin_catalog with plugin=%q lists the ones it has. Nothing was installed", in.Version, pkg.Name, pkg.Name)
			}
			version = &pkg.Versions[at]
		}
		if version == nil {
			return nil, installOut{}, fmt.Errorf("the catalogue has no finished version of %s that server %s can run: plugin_catalog with plugin=%q lists what it has, to install one by name. Nothing was installed", pkg.Name, info.Version, pkg.Name)
		}

		plugins, err := client.Plugins(ctx)
		if err != nil {
			return nil, installOut{}, err
		}
		out := installOut{Installed: pkg.Name, ID: pkg.ID, Version: version.Version, Class: version.Class, Premium: pkg.Premium}
		if have := embyfin.CurrentPlugin(plugins, func(have *embyfin.Plugin) bool { return embyfin.SamePlugin(have.ID, pkg.ID) }); have != nil {
			out.Was = have.Version
		}
		if out.Was != "" && embyfin.CompareVersions(out.Was, version.Version) == 0 {
			return nil, installOut{}, fmt.Errorf("%s %s is the version already installed. Nothing was installed", pkg.Name, out.Was)
		}

		failedBefore, _ := r.failedInstall(ctx)
		if err := client.InstallPackage(ctx, pkg, version); err != nil {
			return nil, installOut{}, fmt.Errorf("the server did not take the install of %s %s: %w", pkg.Name, version.Version, err)
		}

		gaveUp := func() error {
			line, why := r.failedInstall(ctx)
			if line == "" || line == failedBefore {
				return nil
			}

			return fmt.Errorf("the server took the install of %s %s and then gave up on it: %s. Nothing was installed; server_log has the rest", pkg.Name, version.Version, why)
		}

		// the server installs in the background, and says so one of two ways
		for check := range installChecks {
			// a download that fails does so at once, so its log is read early and not at every check
			if check == 4 {
				if err := gaveUp(); err != nil {
					return nil, installOut{}, err
				}
			}

			now, err := client.SystemInfo(ctx)
			if err != nil {
				return nil, installOut{}, fmt.Errorf("the server took the install of %s %s, and could not be read afterwards to see it land: %w", pkg.Name, version.Version, err)
			}
			out.PendingRestart = now.HasPendingRestart

			have, err := client.Plugins(ctx)
			if err != nil {
				return nil, installOut{}, fmt.Errorf("the server took the install of %s %s, and its plugins could not be read afterwards to see it land: %w", pkg.Name, version.Version, err)
			}
			listed := slices.ContainsFunc(have, func(p embyfin.Plugin) bool {
				return embyfin.SamePlugin(p.ID, pkg.ID) && embyfin.CompareVersions(p.Version, version.Version) == 0
			})
			if out.Landed = listed || (now.HasPendingRestart && !info.HasPendingRestart); out.Landed {
				break
			}
			if err := r.pause(ctx); err != nil {
				return nil, installOut{}, err
			}
		}

		// Jellyfin keeps the version moved down from, and from its next start lists it as broken
		if out.Landed && out.Was != "" && embyfin.CompareVersions(out.Was, version.Version) > 0 {
			removed, stuck := client.UninstallNewerPluginVersions(ctx, pkg.ID, version.Version)
			if stuck != nil {
				return nil, installOut{}, fmt.Errorf("%s %s is installed, and a newer version the server keeps could not be taken out, which it will list as broken: %w", pkg.Name, version.Version, stuck)
			}
			out.Removed = removed
		}

		out.Note = "it runs from the server's next start: server_restart restarts it"
		if !out.Landed {
			if err := gaveUp(); err != nil {
				return nil, installOut{}, err
			}
			out.Note = "the server took the install and was not seen to finish it before this answered: it may still be downloading, or a restart was already waiting and hides the sign. server_plugins and server_info show where it stands; it runs from the server's next start"
		}
		if out.Premium {
			out.Note += ". It works only with Emby Premiere"
		}

		return nil, out, nil
	})
	r.beforeAsk("plugin_install", func(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
		return call, r.refuseInstall()
	})
}

func registerPluginSwitch(r *registry) {
	client := r.client

	type switchIn struct {
		Plugin  string `json:"plugin"  jsonschema:"an installed plugin, by name (case-insensitive) or id"`
		Enabled *bool  `json:"enabled" jsonschema:"true to switch the plugin on, false to switch it off"`
	}
	type switchOut struct {
		Plugin         string `json:"plugin"`
		Version        string `json:"version"`
		Before         string `json:"before"          jsonschema:"the plugin's status before: Active, Disabled, Restart and so on"`
		After          string `json:"after"           jsonschema:"its status as the server gives it afterwards"`
		PendingRestart bool   `json:"pending_restart" jsonschema:"the server says a change is waiting for it to be restarted"`
		Note           string `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "plugin_set_state",
		Description: "Switch an installed plugin off or on, on Jellyfin: off, it stays installed with its settings and does not run; on, it runs again. Either takes hold at the server's next start (server_restart): until then the server gives its status as Restart, and does not say a restart is pending. The answer gives the status before and after. Emby has no such switch, and the call is refused there: a plugin is installed or it is not (plugin_uninstall).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in switchIn) (*mcp.CallToolResult, switchOut, error) {
		if in.Enabled == nil {
			return nil, switchOut{}, errors.New("enabled is required: true to switch the plugin on, false to switch it off")
		}
		if client.Backend() != embyfin.Jellyfin {
			return nil, switchOut{}, errors.New("on Emby a plugin has no switch: it is installed or it is not. Nothing was changed; plugin_uninstall takes one out")
		}
		p, err := client.FindPlugin(ctx, in.Plugin)
		if err != nil {
			return nil, switchOut{}, err
		}

		if err := client.SetPluginEnabled(ctx, p, *in.Enabled); err != nil {
			return nil, switchOut{}, err
		}
		now, err := client.FindPlugin(ctx, p.ID)
		if err != nil {
			return nil, switchOut{}, fmt.Errorf("the server took the change, and %s could not be read again to check it: %w", p.Name, err)
		}

		out := switchOut{Plugin: p.Name, Version: p.Version, Before: p.Status, After: now.Status}
		if info, err := client.SystemInfo(ctx); err == nil {
			out.PendingRestart = info.HasPendingRestart
		}
		switch {
		case out.After == pluginAwaitsRestart:
			out.Note = "it takes hold at the server's next start: server_restart restarts it"
		case out.Before == out.After:
			out.Note = "the server gives the same status as before"
		}

		return nil, out, nil
	})
}

func registerPluginUninstall(r *registry) {
	client := r.client

	type uninstallIn struct {
		Plugin  string `json:"plugin"            jsonschema:"an installed plugin, by name (case-insensitive) or id, from server_plugins"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true to uninstall; without it the call is refused with what would go and whether the catalogue could put it back"`
	}
	type uninstallOut struct {
		Uninstalled    string `json:"uninstalled"`
		ID             string `json:"id"`
		Version        string `json:"version"         jsonschema:"the version that was installed, to install again with plugin_install"`
		Offered        string `json:"offered"         jsonschema:"whether the server's catalogue still offers the plugin, and so could install it again"`
		PendingRestart bool   `json:"pending_restart" jsonschema:"the server says a change is waiting for it to be restarted"`
		Note           string `json:"note"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "plugin_uninstall",
		Description: "Take an installed plugin out of the server. It leaves the list at once and stops at the server's next start (server_restart), and what it did stops with it: a metadata or subtitle source, a scheduled task, a notification. It can be installed again with plugin_install only while the server's catalogue offers it, which the answer says, with the version that went; a plugin put in by hand or since withdrawn cannot be brought back from here. A plugin that came with a Jellyfin server cannot be taken out and is refused; Emby lets one it came with go, and its catalogue is the way back. Without confirm=true the call is refused with what would go.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in uninstallIn) (*mcp.CallToolResult, uninstallOut, error) {
		p, err := client.FindPlugin(ctx, in.Plugin)
		if err != nil {
			return nil, uninstallOut{}, err
		}
		if p.Bundled {
			return nil, uninstallOut{}, fmt.Errorf("%s came with the server and the server does not let it be taken out. Nothing was changed", p.Name)
		}

		offered := "the server's catalogue could not be read, so whether the plugin could be installed again is not known"
		if packages, err := client.Packages(ctx); err == nil {
			offered = "the server's catalogue does not offer it, so it could not be installed again from here"
			if at := slices.IndexFunc(packages, func(pkg embyfin.Package) bool { return embyfin.SamePlugin(pkg.ID, p.ID) }); at >= 0 {
				offered = "the server's catalogue offers it, so plugin_install could install it again"
				if !slices.ContainsFunc(packages[at].Versions, func(v embyfin.PackageVersion) bool { return embyfin.CompareVersions(v.Version, p.Version) == 0 }) {
					offered += ", though not at version " + p.Version
				}
			}
		}
		if !in.Confirm {
			return nil, uninstallOut{}, fmt.Errorf("refusing to uninstall %s %s without confirm=true: nothing was changed. It would stop at the server's next start; %s", p.Name, p.Version, offered)
		}

		if err := client.UninstallPlugin(ctx, p); err != nil {
			return nil, uninstallOut{}, fmt.Errorf("the server did not take the uninstall of %s: %w", p.Name, err)
		}

		out := uninstallOut{Uninstalled: p.Name, ID: p.ID, Version: p.Version, Offered: offered, Note: "it stops at the server's next start: server_restart restarts it"}
		if info, err := client.SystemInfo(ctx); err == nil {
			out.PendingRestart = info.HasPendingRestart
		}

		return nil, out, nil
	})
}

// restartLookup is how long reading what a restart would cut off may take before the person is asked about one.
const restartLookup = 30 * time.Second

// busy is what a restart would cut off, read from the server just before one.
type busy struct {
	pending bool     // the server said a change was waiting for a restart
	playing int      // devices playing
	running []string // tasks running
}

// stopping is how a refusal words what would stop the server: a restart, or a shutdown.
type stopping struct{ verb, done, noun, anyway string }

var (
	aRestart  = stopping{"restart", "restarted", "A restart", "restarts it anyway"}
	aShutdown = stopping{"shut down", "shut down", "A shutdown", "shuts it down anyway"}
)

// beforeRestart reads what a restart would cut off, and refuses one that cannot go ahead: a server that can only stop, and a busy one unless told to
// go on anyway. It is read before the person is asked and again before the restart, since what is playing changes while a question waits.
func beforeRestart(ctx context.Context, client *embyfin.Client, evenIfBusy bool) (busy, error) {
	info, err := client.SystemInfo(ctx)
	if err != nil {
		return busy{}, err
	}
	if !info.CanSelfRestart {
		return busy{}, errors.New("the server says it cannot restart itself, only stop, and nothing here could start it again. Nothing was done; restart it where it runs")
	}

	return beforeStopping(ctx, client, busy{pending: info.HasPendingRestart}, evenIfBusy, aRestart)
}

// beforeStopping reads what is playing and running, which stopping the server would cut off, and refuses a busy server unless told to go on anyway.
func beforeStopping(ctx context.Context, client *embyfin.Client, now busy, evenIfBusy bool, how stopping) (busy, error) {
	sessions, err := client.Sessions(ctx)
	if err != nil {
		return busy{}, fmt.Errorf("could not tell whether anything is playing, so the server was not %s: %w", how.done, err)
	}
	for i := range sessions {
		if sessions[i].NowPlayingItem != nil {
			now.playing++
		}
	}

	tasks, err := client.Tasks(ctx)
	if err != nil {
		return busy{}, fmt.Errorf("could not tell whether a task is running, so the server was not %s: %w", how.done, err)
	}
	for i := range tasks {
		if tasks[i].Running() {
			now.running = append(now.running, tasks[i].Name)
		}
	}

	if evenIfBusy || now.playing == 0 && len(now.running) == 0 {
		return now, nil
	}

	var what []string
	if now.playing > 0 {
		what = append(what, fmt.Sprintf("%d playing (session_list says what)", now.playing))
	}
	if len(now.running) > 0 {
		what = append(what, "running: "+strings.Join(now.running, ", "))
	}

	return busy{}, fmt.Errorf("refusing to %s the server while it is busy: %s. %s ends each where it is. Nothing was done; even_if_busy %s", how.verb, strings.Join(what, "; "), how.noun, how.anyway)
}

// awaitRestart watches the server go away and come back after an ask that restarts it, and answers with how it says it is once it does: it answers
// for a moment after taking the ask, then goes, then is back. A nil answer is a server not back before this gave up waiting, and gone whether it was
// seen to go.
func (r *registry) awaitRestart(ctx context.Context) (now *embyfin.SystemInfo, gone bool, err error) {
	for range restartChecks {
		if err := r.pause(ctx); err != nil {
			return nil, gone, err
		}
		if up := r.client.Up(ctx); !up || !gone {
			gone = gone || !up

			continue
		}

		// up to a question is not yet up to its work: it is asked until it says how it is
		info, err := r.client.SystemInfo(ctx)
		if err != nil || info.IsShuttingDown {
			continue
		}

		return info, true, nil
	}

	return nil, gone, nil
}

// atStake is what the person is told a restart costs right now: how many are watching, then the tasks that would end.
func (b busy) atStake() string {
	watching := "Nobody is watching now."
	switch {
	case b.playing == 1:
		watching = "1 is watching now and is cut off."
	case b.playing > 1:
		watching = fmt.Sprintf("%d are watching now and are cut off.", b.playing)
	}
	if len(b.running) == 0 {
		return watching + " No task is running."
	}

	return watching + " It ends " + strings.Join(b.running, ", ") + "."
}

// shutdownChecks is how many times server_shutdown looks for the server to stop answering before it says it did not see it stop.
const shutdownChecks = 60

func registerServerShutdown(r *registry) {
	client := r.client

	type shutdownIn struct {
		Confirm    bool `json:"confirm,omitempty"      jsonschema:"must be true to shut the server down; without it the call says what that would cut off"`
		EvenIfBusy bool `json:"even_if_busy,omitempty" jsonschema:"shut down although something is playing or a task is running: left out, the call is refused with what is"`
	}
	type shutdownOut struct {
		Stopped    bool     `json:"stopped"               jsonschema:"the server was seen to stop answering"`
		WasPlaying int      `json:"was_playing,omitempty" jsonschema:"devices that were playing when the server was shut down"`
		WasRunning []string `json:"was_running,omitempty" jsonschema:"tasks that were running when the server was shut down"`
		Note       string   `json:"note"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "server_shutdown",
		Description: "Shut the media server down: it stops, every stream and running task ends where it is, and it stays down until someone starts it where it runs. Nothing here can start it again, and no other tool works until it is back, so this is for a server about to be moved, repaired or switched off; server_restart is the one that stops it and brings it back. While anything is playing or a task is running the call is refused with what is, unless even_if_busy is set, and without confirm it only says what it would cut off. Where the server runs under something that starts it again by itself, such as a container set to always restart, it comes straight back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in shutdownIn) (*mcp.CallToolResult, shutdownOut, error) {
		before, err := beforeStopping(ctx, client, busy{}, in.EvenIfBusy, aShutdown)
		if err != nil {
			return nil, shutdownOut{}, err
		}
		if !in.Confirm {
			return nil, shutdownOut{}, fmt.Errorf("refusing to shut the server down without confirm=true: nothing was changed. It would stop the server, which nothing here can start again: it stays down until it is started where it runs. %s", before.atStake())
		}

		if err := client.Shutdown(ctx); err != nil {
			return nil, shutdownOut{}, fmt.Errorf("the server did not take the shutdown: %w", err)
		}
		out := shutdownOut{WasPlaying: before.playing, WasRunning: before.running, Note: "the server took the shutdown and was still answering when this gave up watching: server_info says whether it is up"}
		for range shutdownChecks {
			if err := r.pause(ctx); err != nil {
				return nil, shutdownOut{}, err
			}
			if !client.Up(ctx) {
				out.Stopped, out.Note = true, "the server stopped answering, and stays down until it is started where it runs"

				break
			}
		}

		return nil, out, nil
	})
}

func registerServerRestart(r *registry) {
	client := r.client

	// under --ask the person is told how many are watching, and a restart that would be refused is refused before they are asked
	r.beforeAsk("server_restart", func(ctx context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
		var in struct {
			EvenIfBusy bool `json:"even_if_busy"`
		}
		if !sent(call, &in) {
			return call, nil
		}

		ctx, cancel := context.WithTimeout(ctx, restartLookup)
		defer cancel()

		now, err := beforeRestart(ctx, client, in.EvenIfBusy)
		if err != nil {
			return call, err
		}
		call.Risk = now.atStake()

		return call, nil
	})

	type restartIn struct {
		EvenIfBusy bool `json:"even_if_busy,omitempty" jsonschema:"restart although something is playing or a task is running: left out, the call is refused with what is"`
	}
	type restartOut struct {
		Restarted         bool     `json:"restarted"                jsonschema:"the server was seen to go away and come back"`
		ServerVersion     string   `json:"server_version,omitempty" jsonschema:"the version it runs now, which a restart can change when an update was waiting"`
		WasPendingRestart bool     `json:"was_pending_restart"      jsonschema:"the server said a change was waiting for a restart before this"`
		PendingRestart    bool     `json:"pending_restart"          jsonschema:"and whether it still says so"`
		WasPlaying        int      `json:"was_playing,omitempty"    jsonschema:"devices that were playing when the server was restarted"`
		WasRunning        []string `json:"was_running,omitempty"    jsonschema:"tasks that were running when the server was restarted"`
		TookSeconds       int      `json:"took_seconds,omitempty"   jsonschema:"from the ask until the server answered again"`
		Note              string   `json:"note"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "server_restart",
		Description: "Restart the media server: it stops, every stream and running task ends where it is, and it starts again, which is what makes an installed, updated, switched or uninstalled plugin and some settings take hold (pending_restart in server_info). While anything is playing or a task is running the call is refused with what is, unless even_if_busy is set. A server that says it cannot restart itself is refused: it would only stop, and nothing here could start it. The answer waits for the server to go away and come back, up to two minutes, and says whether it did and whether it still wants a restart. Viewers are cut off for as long as that takes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in restartIn) (*mcp.CallToolResult, restartOut, error) {
		before, err := beforeRestart(ctx, client, in.EvenIfBusy)
		if err != nil {
			return nil, restartOut{}, err
		}
		out := restartOut{WasPendingRestart: before.pending, WasPlaying: before.playing, WasRunning: before.running}

		start := time.Now()
		if err := client.Restart(ctx); err != nil {
			return nil, restartOut{}, fmt.Errorf("the server did not take the restart: %w", err)
		}

		now, gone, err := r.awaitRestart(ctx)
		if err != nil {
			return nil, restartOut{}, err
		}
		if now != nil {
			out.Restarted, out.ServerVersion, out.PendingRestart, out.TookSeconds = true, now.Version, now.HasPendingRestart, int(time.Since(start).Seconds())
			out.Note = "the server went away and is back"
			if out.PendingRestart {
				out.Note += ", and still says a change is waiting for a restart"
			}

			return nil, out, nil
		}

		out.Note = "the server took the restart and was not seen to go away and come back before this gave up waiting: server_info says whether it is up"
		if gone {
			out.Note = "the server went away and was not back before this gave up waiting: server_info says when it is"
		}

		return nil, out, nil
	})
}
