# Configuration

Every option can be passed as a command-line flag, as an environment variable, or in a settings file. A flag wins over a variable, and a variable over the file.

## Settings

| Variable | Flag | What it does |
|---|---|---|
| `EMBYFIN_BACKEND` | `--backend`, `-b` | `emby`, the default, or `jellyfin` |
| `EMBYFIN_SERVER` | `--server`, `-s` | The media server's address, such as `https://nas:8920` |
| `EMBYFIN_TOKEN` | `--token`, `-t` | The server's API key |
| `EMBYFIN_CERTIFICATE_FINGERPRINT` | `--certificate-fingerprint` | For a server on https with a certificate of its own: trust only the certificate with this SHA-256 fingerprint |
| `EMBYFIN_ALLOW_HTTP_FOR` | `--allow-http-for` | Talk over plain http to the servers listed and no other; see below |
| `EMBYFIN_ALLOW_HTTP` | `--allow-http` | Talk to any server over plain http on the network; see below |
| `EMBYFIN_ENABLE_WRITE` | `--enable-write` | Load the tools that change something; see below |
| `EMBYFIN_ENABLE_DELETE` | `--enable-delete` | Load the tools that delete as well; needs `--enable-write` |
| `EMBYFIN_ASK` | `--ask` | Ask the person before each call of a tool that writes or deletes; needs `--enable-write` |
| `EMBYFIN_TOOLSETS` | `--toolsets` | Groups of tools to load, `core` by default; see [toolsets.md](toolsets.md) |
| `EMBYFIN_ALLOW_TOOLS` | `--allow-tools` | Load these tools by name; see [toolsets.md](toolsets.md#allow-and-deny-lists) |
| `EMBYFIN_DENY_TOOLS` | `--deny-tools` | Never load these tools |
| `EMBYFIN_USER` | `--user` | The account tools acting for a user default to; see below |
| `EMBYFIN_USER_ONLY` | `--user-only` | Act only for `EMBYFIN_USER`; see below |
| `EMBYFIN_TMDB_TOKEN` | `--tmdb-token` | A TMDB key; see below |
| `EMBYFIN_ANIME_LIST` | `--anime-list` | Where `audit_anime_ids` reads the Anime-Lists mapping: a URL or a file |
| `EMBYFIN_LOG` | `--log` | How much to log; see below |
| `EMBYFIN_LISTEN` | `--listen` | Serve over HTTP on this address, such as `:8080`, instead of stdio; see [service.md](service.md) |
| `EMBYFIN_AUTH_TOKEN` | `--auth-token` | The bearer token an HTTP client must send; required with `--listen` |
| `EMBYFIN_ALLOW_NO_AUTH` | `--allow-no-auth` | Serve HTTP with no token at all: anyone who can reach the port can use every tool |
| `EMBYFIN_CONFIG` | `--config` | Read settings from this file and no other |

### The API key

Make the key in the server's dashboard: under Advanced, API Keys on Emby, and under API Keys on Jellyfin.

An API key acts as the server, not as a user. So the tools that read or change watch state take a `user`, by name or id, and default to the first administrator.

`EMBYFIN_USER` sets that default to another account. `EMBYFIN_USER_ONLY` also refuses any other account, and keeps `user_list`, `user_options`, `item_last_watched` and `server_activity` to it, for an instance that serves one person. Sessions and devices are the whole server's and still name everyone: leave their tools out with `EMBYFIN_DENY_TOOLS`. Lookups the server answers only for an administrator still use the first one.

### Plain http

A server address on plain http is refused, because the API key would cross the network where anything on the way can read it. Use the server's https address.

- A server on this machine, at `localhost` or `127.0.0.1`, is taken over http as before.
- For a server that offers only http, on a network you trust, name it in `EMBYFIN_ALLOW_HTTP_FOR`: its address, or its host and port, such as `nas:8096`. Several are split by commas.
- `EMBYFIN_ALLOW_HTTP` allows plain http for any server. Set one or the other, not both.

### Writing

A session only reads until `EMBYFIN_ENABLE_WRITE` is set. Without it a tool that changes something is absent from the tool list, not refused when called.

`EMBYFIN_ENABLE_DELETE` and `EMBYFIN_ASK` each need it, and the server refuses to start with either alone.

### Deleting

`EMBYFIN_ENABLE_DELETE`, beside `EMBYFIN_ENABLE_WRITE`, loads the seven tools that delete:

- `item_delete`, which removes the item's files, and a film's or a series' whole folder.
- `item_orphans_delete`, `library_delete`, `playlist_delete`, `collection_delete`, `user_delete` and `plugin_uninstall`.

It also allows `library_edit`'s `remove_paths`, `task_run` of anything but a scan, and `plugin_install`.

### Asking first

With `EMBYFIN_ASK` each call of a tool that writes or deletes stops and asks the person at the client. They are shown the tool, what it can do and what it was called with, passwords blanked.

- Yes runs it. No, or closing the question, does not.
- A client that cannot ask its user is refused the call. Over HTTP only a client on the newest protocol can be asked.
- It loads nothing more. The tools that delete, `library_edit`'s `remove_paths`, `task_run` of anything but a scan and `plugin_install` still need `EMBYFIN_ENABLE_DELETE`: without it such a call is refused before anyone is asked, and with both set it asks too.
- A delete tool called without `confirm` only says what it would remove, so that call is not asked about.
- Without `EMBYFIN_ENABLE_WRITE` the server refuses to start: nothing is loaded to ask about.

`embyfin-mcp tools --enable-write --ask` marks the tools that ask.

### The TMDB key

`EMBYFIN_TMDB_TOKEN` takes a TMDB API Read Access Token, or the older API Key. It turns on:

- `audit_provider`: films' ids and runtimes, and episodes' runtimes, checked against TMDB.
- `audit_missing_episodes` with `provider: true`: each series' whole run.
- In `audit_file_path`: the episode TMDB gives a file's title to, a film's alternative titles, and what TMDB's search finds by a path's title.
- `show_missing` on servers that keep no record of a series' run.

Answers are kept an hour. `provider_cache_clear` forgets them at once.

### The anime list

`EMBYFIN_ANIME_LIST` defaults to the list on GitHub, fetched once a day.

### Logging

`EMBYFIN_LOG` sets the log level. A word that is no level stops the start.

- `WARN` is the default.
- `INFO` adds a line for every call of a write or delete tool.
- `TRACE` adds every request to the server and its answer, with keys blanked.

## The settings file

Put a `.embyfin-mcp` file in your home folder. No file in the current folder is read.

Each line is `NAME=value`, named as the environment names it, with or without `EMBYFIN_`, or as the flag is:

```env
BACKEND=jellyfin
SERVER=https://nas:8920
TOKEN=ey...
TMDB_TOKEN=...
```

A flag or an environment variable beats the file. A name in the file that is no setting stops the start, and says which.

`--config` or `EMBYFIN_CONFIG` names the file to read, and it is then the only one read. Nothing in `~/.embyfin-mcp` reaches that run. A file that is named and is not there stops the server from starting.

## Registering it with Claude Code

From the shell, passing settings as environment variables:

```bash
claude mcp add embyfin -e EMBYFIN_SERVER=https://nas:8920 -e EMBYFIN_TOKEN=... -- embyfin-mcp serve
```

Or in `.mcp.json`:

```json
{
  "mcpServers": {
    "embyfin": {
      "command": "embyfin-mcp",
      "args": ["serve"],
      "env": {
        "EMBYFIN_BACKEND": "jellyfin",
        "EMBYFIN_SERVER": "https://nas:8920",
        "EMBYFIN_TOKEN": "...",
        "EMBYFIN_TOOLSETS": "curation",
        "EMBYFIN_ENABLE_WRITE": "true"
      }
    }
  }
}
```

`embyfin-mcp info` is a quick connectivity check.

## Two servers at once

Run one instance for each server, each with a settings file of its own, and register each under its own name. A client keeps their tools apart by that name, so the same question can be put to both.

```json
{
  "mcpServers": {
    "emby": { "command": "embyfin-mcp", "args": ["serve"] },
    "jellyfin": { "command": "embyfin-mcp", "args": ["serve", "--config", "~/.embyfin-mcp-jf"] }
  }
}
```

The first reads `~/.embyfin-mcp` as usual. The second reads `~/.embyfin-mcp-jf`, which sets `BACKEND=jellyfin` with its own `SERVER` and `TOKEN`.
