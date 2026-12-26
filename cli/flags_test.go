package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/embyfin-mcp/tools"
	"github.com/katbyte/go-kt/mcp/registry"
)

// options is what a choice of tools registers, for a choice that does not contradict itself.
func options(t *testing.T, sel registry.Selection) tools.Options {
	t.Helper()

	opts, err := (&FlagData{Tools: sel}).ToolOptions()
	if err != nil {
		t.Fatal(err)
	}

	return opts
}

// The binary registers core and nothing else unless asked, so a client that just points embyfin-mcp at a server does not spend thousands of tokens of
// context on tools it will not call.
func TestDefaultToolsetsIsCore(t *testing.T) {
	t.Parallel()

	opts := options(t, registry.Selection{})
	if !slices.Equal(opts.Toolsets, []string{"core"}) {
		t.Errorf("default toolsets = %v, want [core]", opts.Toolsets)
	}

	got, err := tools.Describe(opts)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(got))
	for _, ti := range got {
		names = append(names, ti.Name)
		if ti.Kind != "read" {
			t.Errorf("%s is %s; the default set should never change server state", ti.Name, ti.Kind)
		}
	}
	want := slices.Clone(tools.Toolsets["core"])
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("default registered %v, want %v", names, want)
	}
}

// An explicit --toolsets replaces the default rather than adding to it, and the other flags reach the options.
func TestExplicitToolsetsOverrideTheDefault(t *testing.T) {
	t.Parallel()

	opts, err := (&FlagData{Tools: registry.Selection{Toolsets: []string{testAll}, EnableWrite: true, EnableDelete: true, Ask: true, Allow: []string{"a"}, Deny: []string{"b"}}, TMDBToken: "k"}).ToolOptions()
	if err != nil {
		t.Fatal(err)
	}
	if !opts.EnableWrite || !opts.EnableDelete || !opts.Ask || opts.TMDBToken != "k" || len(opts.Allow) != 1 || len(opts.Deny) != 1 {
		t.Errorf("options lost a flag: %+v", opts)
	}
	got, err := tools.Describe(tools.Options{Toolsets: opts.Toolsets})
	if err != nil {
		t.Fatal(err)
	}

	if len(got) <= len(tools.Toolsets["core"]) {
		t.Errorf("--toolsets all registered %d tools, want the whole surface", len(got))
	}
}

// A session only reads unless --enable-write is given.
func TestReadingIsTheDefault(t *testing.T) {
	t.Parallel()

	got, err := tools.Describe(options(t, registry.Selection{Toolsets: []string{testAll}}))
	if err != nil {
		t.Fatal(err)
	}

	for _, ti := range got {
		if ti.Kind != "read" {
			t.Errorf("%s is a %s tool, want only tools that read", ti.Name, ti.Kind)
		}
	}
}

// An allow list with no --toolsets is the whole of what loads, chosen from every tool, with the default core not put beside it. Beside --toolsets it
// adds the tools it names to the sets.
func TestAnAllowListChoosesFromEveryTool(t *testing.T) {
	t.Parallel()

	names := func(sel registry.Selection) []string {
		t.Helper()

		// the essential preset names a tool that writes
		sel.EnableWrite = true
		got, err := tools.Describe(options(t, sel))
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(got))
		for _, ti := range got {
			out = append(out, ti.Name)
		}

		return out
	}
	essential, organise := []string{"essential"}, []string{"organise"}

	if opts := options(t, registry.Selection{Allow: essential}); len(opts.Toolsets) != 0 {
		t.Errorf("an allow list kept the default toolsets: %v", opts.Toolsets)
	}
	want := slices.Clone(tools.EssentialTools)
	slices.Sort(want)
	if got := names(registry.Selection{Allow: essential}); !slices.Equal(got, want) {
		t.Errorf("--allow-tools essential = %v, want %v", got, want)
	}
	got := names(registry.Selection{Allow: []string{"library_*,item_get,user_*"}})
	for _, name := range []string{"library_list", "library_episodes", "library_scan", "item_get", "user_next_up", "user_list", "user_stats"} {
		if !slices.Contains(got, name) {
			t.Errorf("library_*,item_get,user_* lacks %s: %v", name, got)
		}
	}
	for _, name := range got {
		if !strings.HasPrefix(name, "library_") && !strings.HasPrefix(name, "user_") && name != "item_get" {
			t.Errorf("library_*,item_get,user_* registered %s", name)
		}
	}
	// beside --toolsets it adds to them: the sets, and the tools named as well
	with := func(base []string, more ...string) []string {
		out := slices.Clone(base)
		for _, name := range more {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		slices.Sort(out)

		return out
	}
	watching := names(registry.Selection{Toolsets: []string{testWatching}})
	if got := names(registry.Selection{Toolsets: []string{testWatching}, Allow: essential}); !slices.Equal(got, with(watching, want...)) {
		t.Errorf("--toolsets watching --allow-tools essential = %v, want %v", got, with(watching, want...))
	}
	organised := names(registry.Selection{Toolsets: organise})
	if got := names(registry.Selection{Toolsets: organise, Allow: []string{"task_list"}}); !slices.Equal(got, with(organised, "task_list")) {
		t.Errorf("--toolsets organise --allow-tools task_list = %v", got)
	}
	// the five beside a set that holds none of the two it lacked: once refused, now the set and the five
	if got := names(registry.Selection{Toolsets: organise, Allow: essential}); !slices.Equal(got, with(organised, want...)) || !slices.Contains(got, "user_next_up") {
		t.Errorf("--toolsets organise --allow-tools essential = %v", got)
	}
	// with neither, the default is still core
	if opts := options(t, registry.Selection{}); !slices.Equal(opts.Toolsets, DefaultToolsets) {
		t.Errorf("no flags = %v", opts.Toolsets)
	}
}
