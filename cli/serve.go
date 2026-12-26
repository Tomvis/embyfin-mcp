package cli

import (
	"github.com/katbyte/embyfin-mcp/tools"
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

func serveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the MCP server (stdio by default, HTTP with --listen)",
		Long: `Runs the MCP server for AI clients such as Claude Code.

Without --listen it speaks MCP over stdio: register it in .mcp.json with the EMBYFIN_*
environment variables set. With --listen (EMBYFIN_LISTEN, e.g. :8080) it serves the
Streamable HTTP transport at /mcp instead, for an always-on deployment such as the
docker-compose.yml in this repo. --auth-token (EMBYFIN_AUTH_TOKEN) is then required, and
clients must send "Authorization: Bearer <token>"; to serve with no token at all, which
lets anyone who can reach the port use every tool, say so with --allow-no-auth
(EMBYFIN_ALLOW_NO_AUTH=true).`,
		Args:          cobra.NoArgs,
		PreRunE:       ValidateParams(connectionParams),
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true

			f := GetFlags()
			client, err := f.NewClient()
			if err != nil {
				return err
			}

			srv := newServer()

			opts, err := f.ToolOptions()
			if err != nil {
				return err
			}

			registered, err := tools.RegisterAll(srv, client, opts)
			if err != nil {
				return err
			}
			clog.Log.Infof("registered %d tools", len(registered))

			if asks := asking(opts); asks > 0 {
				clog.Log.Infof("%d of them ask the person at the client before each call (--ask)", asks)
			}

			return server.Run(cmd.Context(), srv, f.serveOptions())
		},
	}
}

// asking is how many of the tools the options register ask the person at the client before each call.
func asking(opts tools.Options) int {
	list, err := tools.Describe(opts)
	if err != nil {
		return 0
	}

	n := 0
	for _, t := range list {
		if t.Asks {
			n++
		}
	}

	return n
}

// newServer is the MCP server before any tool is registered: who it says it is, and what it tells a client that connects, which is what go-kt says of
// every server and then this one's own words.
func newServer() *mcp.Server {
	// tools that take or answer the same type share its schema once they have been called
	return mcp.NewServer(&mcp.Implementation{
		Name:    "embyfin",
		Title:   "Emby/Jellyfin Library Curator",
		Version: version.Version,
	}, &mcp.ServerOptions{Instructions: server.Instructions(tools.Instructions...), Capabilities: server.FixedTools(), SchemaCache: mcp.NewSchemaCache()})
}

// serveOptions is how this tool serves: stdio, or HTTP at --listen behind
// --auth-token, with the health probe a container asks outside the check.
func (f *FlagData) serveOptions() server.Options {
	return server.Options{
		Listen:      f.Listen,
		AuthToken:   f.AuthToken,
		AllowNoAuth: f.AllowNoAuth,
		Name:        "embyfin-mcp",
		EnvPrefix:   "EMBYFIN",
	}
}
