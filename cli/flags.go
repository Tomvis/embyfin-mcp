package cli

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/katbyte/embyfin-mcp/tools"
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/httpc"
	apiclient "github.com/katbyte/pandorest/client"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type FlagData struct {
	Backend                string   `mapstructure:"backend"`
	Server                 string   `mapstructure:"server"`
	Token                  string   `mapstructure:"token"`
	CertificateFingerprint string   `mapstructure:"certificate-fingerprint"`
	AllowHTTP              bool     `mapstructure:"allow-http"`
	ReadOnly               bool     `mapstructure:"read-only"`
	EnableWrite            bool     `mapstructure:"enable-write"`
	EnableDelete           bool     `mapstructure:"enable-delete"`
	Ask                    bool     `mapstructure:"ask"`
	Toolsets               []string `mapstructure:"toolsets"`
	AllowTools             []string `mapstructure:"allow-tools"`
	DenyTools              []string `mapstructure:"deny-tools"`
	Listen                 string   `mapstructure:"listen"`
	AuthToken              string   `mapstructure:"auth-token"`
	AllowNoAuth            bool     `mapstructure:"allow-no-auth"`
	TMDBToken              string   `mapstructure:"tmdb-token"`
	TMDBKey                string   `mapstructure:"tmdb-key"`
	AnimeList              string   `mapstructure:"anime-list"`
}

// envNames binds each flag to its environment variable.
var envNames = map[string]string{ //nolint:gosec // G101: these are env var names, not credentials
	"backend":                 "EMBYFIN_BACKEND",
	"server":                  "EMBYFIN_SERVER",
	"token":                   "EMBYFIN_TOKEN",
	"certificate-fingerprint": "EMBYFIN_CERTIFICATE_FINGERPRINT",
	"allow-http":              "EMBYFIN_ALLOW_HTTP",
	"read-only":               "EMBYFIN_READ_ONLY",
	"enable-write":            "EMBYFIN_ENABLE_WRITE",
	"enable-delete":           "EMBYFIN_ENABLE_DELETE",
	"ask":                     "EMBYFIN_ASK",
	"toolsets":                "EMBYFIN_TOOLSETS",
	"allow-tools":             "EMBYFIN_ALLOW_TOOLS",
	"deny-tools":              "EMBYFIN_DENY_TOOLS",
	"listen":                  "EMBYFIN_LISTEN",
	"auth-token":              "EMBYFIN_AUTH_TOKEN",
	"allow-no-auth":           "EMBYFIN_ALLOW_NO_AUTH",
	"tmdb-token":              "EMBYFIN_TMDB_TOKEN",
	"tmdb-key":                "EMBYFIN_TMDB_KEY",
	"anime-list":              "EMBYFIN_ANIME_LIST",
}

// persistent is the flag set configureFlags bound, for the settings that
// have to be read source by source rather than through viper.
var persistent *pflag.FlagSet

func configureFlags(root *cobra.Command) error {
	pflags := root.PersistentFlags()

	pflags.StringP("backend", "b", "emby", "media server backend: emby or jellyfin")
	pflags.StringP("server", "s", "", "the media server's url, e.g. http://nas:8096")
	pflags.StringP("token", "t", "", "the media server API key (consider exporting to EMBYFIN_TOKEN instead)")
	pflags.String("certificate-fingerprint", "", "for a server on https with a certificate of its own: trust only the certificate with this SHA-256 fingerprint, whatever name is on it")
	pflags.Bool("allow-http", false, "talk to a media server over plain http on the network, where anything on the way can read the API key. A server on this machine needs no flag")
	pflags.Bool("enable-write", false, "register the tools that change something; without it every tool only reads")
	pflags.Bool("enable-delete", false, "register the tools that delete as well: media files, libraries, what a removed library left, playlists, collections and accounts; needs --enable-write")
	pflags.Bool("ask", false, "ask the person at the client before each call of a tool that writes or deletes: yes runs it, anything else does not, and a client that cannot ask its user is refused; needs --enable-write")
	pflags.Bool("read-only", false, "register only tools that never change anything: the default, said out loud, and refused beside --enable-write or --ask")
	pflags.StringSlice("toolsets", nil, "groups of tools to register: all, core (default), curation, watching, organise, remote, admin, or a resource family like item (core is always included)")
	pflags.StringSlice("allow-tools", nil, "register these tools by name: names, prefix globs like library_*, or the essential preset. On its own, only these; beside --toolsets, these as well as the sets")
	pflags.StringSlice("deny-tools", nil, "never register these tools, whatever asked for them: names or prefix globs like *_delete")
	pflags.String("listen", "", "serve MCP over HTTP on this address (e.g. :8080) instead of stdio")
	pflags.String("auth-token", "", "bearer token required on the HTTP endpoint (consider exporting to EMBYFIN_AUTH_TOKEN instead)")
	pflags.Bool("allow-no-auth", false, "serve HTTP with no bearer token: anyone who can reach the port can use every tool")
	pflags.String("tmdb-token", "", "TMDB API Read Access Token, or the older API Key, enables the provider-backed audits and show_missing's fallback (consider exporting to EMBYFIN_TMDB_TOKEN instead)")
	pflags.String("tmdb-key", "", "the same as --tmdb-token, by its older name")
	pflags.String("anime-list", "", "where audit_anime_ids reads the Anime-Lists mapping from: a URL or a file (default the list on GitHub)")
	pflags.String("config", "", "read settings from this file and no other, in place of ./.embyfin-mcp or ~/.embyfin-mcp: how a second instance serves a second server (or export EMBYFIN_CONFIG)")

	persistent = pflags
	m := envNames

	for name, env := range m {
		if err := viper.BindPFlag(name, pflags.Lookup(name)); err != nil {
			return fmt.Errorf("error binding '%s' flag: %w", name, err)
		}

		if env != "" {
			if err := viper.BindEnv(name, env); err != nil {
				return fmt.Errorf("error binding '%s' to env '%s' : %w", name, env, err)
			}
		}
	}

	return nil
}

// configEnv names the settings file from the environment, as --config does
// on the command line.
const configEnv = "EMBYFIN_CONFIG"

// configPath is the settings file a run was told to read, "" for none: the
// flag's, then the environment's. A leading ~/ is the home directory, for a
// client that hands its arguments over without a shell to expand it.
func configPath() string {
	path := os.Getenv(configEnv)
	if persistent != nil {
		if fl := persistent.Lookup("config"); fl != nil && fl.Changed {
			path = fl.Value.String()
		}
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, rest)
		}
	}

	return path
}

// loadConfig reads the settings file, once the flags are parsed: the one
// --config or EMBYFIN_CONFIG names and no other, or else the first
// .embyfin-mcp found in the working directory and then in $HOME.
//
// A file that was named and cannot be read is an error: an instance meant
// for one server must not come up with another's settings, or with none. One
// merely absent from the usual places is not.
func loadConfig() error {
	viper.SetConfigType("env")
	if path := configPath(); path != "" {
		viper.SetConfigFile(path)
		if err := viper.ReadInConfig(); err != nil {
			return fmt.Errorf("reading the settings file %s (--config / %s): %w", path, configEnv, unquoted(err))
		}
	} else {
		viper.SetConfigName(".embyfin-mcp")
		// viper reads the first file it finds, so the working directory comes
		// first: a per-project .embyfin-mcp overrides the one in $HOME
		viper.AddConfigPath(".")
		if home, err := os.UserHomeDir(); err == nil {
			viper.AddConfigPath(home)
		}
		if err := viper.ReadInConfig(); err != nil {
			if _, ok := errors.AsType[viper.ConfigFileNotFoundError](err); !ok {
				clog.Log.Errorf("Error reading config file %s: %v", viper.ConfigFileUsed(), unquoted(err))
			}
		}
	}

	// a config file spells a setting the way the environment does, less
	// the prefix - TMDB_TOKEN for --tmdb-token - and viper only matches a key
	// spelled as the flag is, so every two-word setting was ignored. Carried
	// across as defaults, they still lose to a flag or the environment.
	for name := range envNames {
		if alt := strings.ReplaceAll(name, "-", "_"); alt != name && viper.InConfig(alt) {
			viper.SetDefault(name, viper.Get(alt))
		}
	}

	return nil
}

// GetFlags returns the fully populated FlagData.
// We must unmarshal from Viper instead of using globally bound pflags variables
// because pflags only parses command-line arguments. Viper merges environment
// variables (and config files) on top of the CLI flags.
func GetFlags() *FlagData {
	var f FlagData
	if err := viper.Unmarshal(&f); err != nil {
		clog.Log.Fatalf("failed to unmarshal configuration: %v", err)
	}
	f.TMDBToken = tmdbCredential()

	return &f
}

// tmdbCredential is the TMDB token by either of its names, from the highest
// source that sets one: a flag, then the environment, then the config file.
// viper settles each name on its own, so left to it a TMDB_TOKEN in the file
// would beat a --tmdb-key on the command line.
func tmdbCredential() string {
	names := []string{"tmdb-token", "tmdb-key"}
	sources := []func(name string) string{
		func(name string) string {
			if persistent != nil {
				if fl := persistent.Lookup(name); fl != nil && fl.Changed {
					return fl.Value.String()
				}
			}
			return ""
		},
		func(name string) string { return os.Getenv(envNames[name]) },
		func(name string) string { return viper.GetString(strings.ReplaceAll(name, "-", "_")) },
	}
	for _, source := range sources {
		for _, name := range names {
			if v := source(name); v != "" {
				return v
			}
		}
	}

	return ""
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
	if f.AllowHTTP {
		opts = append(opts, apiclient.WithPlainHTTP())
	}

	c, err := embyfin.New(embyfin.Backend(strings.ToLower(f.Backend)), f.Server, f.Token, opts...)
	if errors.Is(err, apiclient.ErrPlainHTTP) {
		return nil, fmt.Errorf("%w, or allow plain http with --allow-http / EMBYFIN_ALLOW_HTTP", err)
	}

	return c, err
}

// DefaultToolsets is what the binary registers when neither --toolsets nor
// --allow-tools is given: enough to find things and read them, and nothing
// that writes. The whole surface is thousands of tokens of tool definitions
// before a question is asked, which is a poor thing to spend a client's
// context on by default. Ask for more with --toolsets, or --toolsets all for
// everything.
var DefaultToolsets = []string{"core"}

// ToolOptions maps the flags onto the tool registration options. An allow list with no --toolsets is the whole of what loads: it already says which
// tools, so the default set is not put beside it. Beside --toolsets it adds the tools it names to the sets.
//
// A session only reads unless --enable-write says otherwise. --read-only says what is already so: beside --enable-write or --ask it is a
// contradiction, and refused.
func (f *FlagData) ToolOptions() (tools.Options, error) {
	if f.ReadOnly && f.EnableWrite {
		return tools.Options{}, errors.New("--read-only and --enable-write contradict each other: give one")
	}

	if f.ReadOnly && f.Ask {
		return tools.Options{}, errors.New("--read-only and --ask contradict each other: give one")
	}

	sets := f.Toolsets
	if len(sets) == 0 && len(f.AllowTools) == 0 {
		sets = DefaultToolsets
	}

	return tools.Options{
		EnableWrite:  f.EnableWrite,
		EnableDelete: f.EnableDelete,
		Ask:          f.Ask,
		Toolsets:     sets,
		Allow:        f.AllowTools,
		Deny:         f.DenyTools,
		TMDBKey:      cmp.Or(f.TMDBToken, f.TMDBKey),
		AnimeList:    f.AnimeList,
	}, nil
}

// aLine is how the settings reader quotes a line it cannot read.
var aLine = regexp.MustCompile("line `[^`]*`")

// unquoted is why a settings file could not be read, without the line that could not be read: the reader's error repeats that line whole, and
// the line may hold a key.
func unquoted(err error) error {
	said := err.Error()
	if !aLine.MatchString(said) {
		return err
	}

	return errors.New(aLine.ReplaceAllString(said, "a line") + ": each line is NAME=value, a setting of two words written as the environment writes it, as TMDB_TOKEN")
}
