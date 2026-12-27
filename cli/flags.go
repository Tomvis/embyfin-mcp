package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/katbyte/embyfin-mcp/tools"
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/settings"
	apiclient "github.com/katbyte/pandorest/client"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	toolName = "embyfin-mcp"
	// envPrefix starts every environment variable the tool reads: EMBYFIN_SERVER for --server
	envPrefix = "EMBYFIN"
)

// FlagData is every setting the tool takes. The command line fills what was typed, and load the rest from the environment and the settings file.
type FlagData struct {
	Backend                string
	Server                 string
	Token                  string
	CertificateFingerprint string

	// Plain is how far it may talk to the media server over plain http: the two flags every server with such a choice shares, declared by go-kt
	Plain settings.PlainHTTP

	TMDBToken string
	AnimeList string

	// User is the account the tools that act for a user default to, and UserOnly refuses every other one
	User     string
	UserOnly bool

	// Tools is which tools a session gets and Serve is how the server is reached: the settings every server shares, declared by go-kt
	Tools registry.Selection
	Serve server.Options

	// flags holds every setting, and from says where one not typed comes from
	flags *pflag.FlagSet
	from  settings.From
}

func configureFlags(root *cobra.Command) *FlagData {
	pflags := root.PersistentFlags()
	f := &FlagData{Plain: settings.PlainHTTP{Server: "the media server", Secret: "the API key"}, Serve: server.Options{Name: toolName, EnvPrefix: envPrefix}, flags: pflags, from: settings.From{Prefix: envPrefix, File: "." + toolName}}

	pflags.StringVarP(&f.Backend, "backend", "b", "emby", "media server backend: emby or jellyfin")
	pflags.StringVarP(&f.Server, "server", "s", "", "the media server's url, e.g. https://nas:8920")
	pflags.StringVarP(&f.Token, "token", "t", "", "the media server API key (consider exporting to EMBYFIN_TOKEN instead)")
	pflags.StringVar(&f.CertificateFingerprint, "certificate-fingerprint", "", "for a server on https with a certificate of its own: trust only the certificate with this SHA-256 fingerprint, whatever name is on it")
	settings.PlainHTTPFlags(pflags, &f.Plain)
	pflags.StringVar(&f.User, "user", "", "the account, by name or id, that tools acting for a user default to, in place of the first administrator")
	pflags.BoolVar(&f.UserOnly, "user-only", false, "act only for --user: naming another account is refused, and account lists show only it")

	pflags.StringVar(&f.TMDBToken, "tmdb-token", "", "TMDB API Read Access Token, or the older API Key, enables the provider-backed audits and show_missing's fallback (consider exporting to EMBYFIN_TMDB_TOKEN instead)")
	pflags.StringVar(&f.AnimeList, "anime-list", "", "where audit_anime_ids reads the Anime-Lists mapping from: a URL or a file (default the list on GitHub)")

	registry.Flags(pflags, &f.Tools, "groups of tools to register: all, "+strings.Join(toolsetOrder, ", ")+" (core by default, and always included), or a resource family like item")
	server.Flags(pflags, &f.Serve)
	settings.Flags(pflags, f.from)

	return f
}

// load fills every setting not typed on the command line from the environment, or else from the settings file. A command that reads a setting calls
// it first; one that reads none, as version, still runs beside a settings file that is wrong. A setting that is wrong is said alone, with no list of
// every flag after it.
func (f *FlagData) load(cmd *cobra.Command) error {
	if err := settings.Load(f.flags, f.from); err != nil {
		cmd.SilenceUsage = true

		return err
	}

	return nil
}

// connection fills the settings, and refuses a start with no media server to reach, no key for it, or a plain http choice that contradicts itself,
// before anything is asked of one.
func (f *FlagData) connection(cmd *cobra.Command) error {
	if err := f.load(cmd); err != nil {
		return err
	}

	if f.Server == "" {
		return errors.New("server parameter can't be empty")
	}

	if f.Token == "" {
		return errors.New("token parameter can't be empty")
	}

	return f.Plain.Check(f.from)
}

// NewClient is the client for the server the flags name. Its requests are traced to the application's log, which shows them at trace level alone
// (EMBYFIN_LOG=trace), with keys and passwords blanked. Given a fingerprint, it speaks only to a server showing that certificate.
func (f *FlagData) NewClient() (*embyfin.Client, error) {
	opts := []apiclient.Option{apiclient.WithLog(clog.Log)}
	if f.CertificateFingerprint != "" {
		pinned, err := httpc.Certificate{Fingerprint: f.CertificateFingerprint}.TLS()
		if err != nil {
			return nil, fmt.Errorf("the certificate fingerprint (--certificate-fingerprint / EMBYFIN_CERTIFICATE_FINGERPRINT): %w", err)
		}
		opts = append(opts, apiclient.WithTLS(pinned))
	}
	if f.Plain.Allow {
		opts = append(opts, apiclient.WithPlainHTTP())
	}
	if len(f.Plain.For) > 0 {
		opts = append(opts, apiclient.WithPlainHTTPFor(f.Plain.For...))
	}

	c, err := embyfin.New(embyfin.Backend(strings.ToLower(f.Backend)), f.Server, f.Token, opts...)
	if errors.Is(err, apiclient.ErrPlainHTTP) {
		return nil, fmt.Errorf("%w; %s", err, f.Plain.Hint(f.from, f.Server))
	}

	return c, err
}

// DefaultToolsets is what the binary registers when neither --toolsets nor --allow-tools is given: enough to find things and read them, and nothing
// that writes. The whole surface is thousands of tokens of tool definitions before a question is asked, which is a poor thing to spend a client's
// context on by default. Ask for more with --toolsets, or --toolsets all for everything.
var DefaultToolsets = []string{"core"}

// ToolOptions maps the flags onto the tool registration options, refusing deletes or asking with writes off. An allow list with no --toolsets is the
// whole of what loads: it already says which tools, so the default set is not put beside it. Beside --toolsets it adds the tools it names to the
// sets.
func (f *FlagData) ToolOptions() (tools.Options, error) {
	if err := f.Tools.Check(envPrefix); err != nil {
		return tools.Options{}, err
	}
	sel := f.Tools.WithDefaultSets(DefaultToolsets...)

	return tools.Options{
		EnableWrite:  sel.EnableWrite,
		EnableDelete: sel.EnableDelete,
		Ask:          sel.Ask,
		Toolsets:     sel.Toolsets,
		Allow:        sel.Allow,
		Deny:         sel.Deny,
		TMDBToken:    f.TMDBToken,
		AnimeList:    f.AnimeList,
		User:         f.User,
		UserOnly:     f.UserOnly,
	}, nil
}
