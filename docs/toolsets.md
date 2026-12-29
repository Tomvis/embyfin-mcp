# Choosing which tools load

The default is `core`: six tools that read, about 2,000 tokens. A session only reads until `--enable-write` is set.

Every tool's definition takes room in the client's context before anyone asks a question. The whole surface is about 44,900 tokens, which is a poor way to spend a client's context by default. So a session loads the groups it needs.

## Toolsets

`--toolsets` or `EMBYFIN_TOOLSETS` names the groups to load. `core` comes along with whatever else is asked for, because nothing else can find a library or open an item.

| Toolset | Tools | With core | About, in tokens |
|---|---|---|---|
| `core` (default) | 6 | 6 | 2,000 |
| `remote` | 4 | 10 | 2,800 |
| `livetv` | 6 | 12 | 2,900 |
| `admin` | 41 | 47 | 14,900 |
| `watching` | 10 | 16 | 4,300 |
| `organise` | 10 | 16 | 5,400 |
| `curation` | 46 | 52 | 24,500 |
| `all` | 123 | 123 | 44,900 |

- **`curation`** is for curating a library: every audit but `audit_orphans`, and everything that fixes what they find.
- **`admin`** holds cleaning up after a removed library; see [recovery.md](recovery.md).
- **`livetv`** is Live TV: channels, the guide, and what is set to record. On Emby it needs Emby Premiere.
- **`all`** loads every tool.

How the tokens are counted:

- They are what the model sees: each tool's name, description and input schema.
- They are measured over a real `tools/list` at four bytes a token, with `--enable-write` and `--enable-delete`.
- Every tool also carries an output schema, another 73,000 tokens across `all`. Clients keep that to themselves to check answers, and do not send it to the model.

## Families

`--toolsets` also takes a resource family, which is every tool with that prefix: `audit`, `collection`, `item`, `library`, `livetv`, `metadata`, `person`, `plan`, `playlist`, `plugin`, `provider`, `quality`, `server`, `session`, `show`, `task` and `user`.

```sh
EMBYFIN_TOOLSETS=all                # every tool that reads
EMBYFIN_TOOLSETS=curation EMBYFIN_ENABLE_WRITE=true   # audits plus everything that fixes what they find
EMBYFIN_TOOLSETS=watching,remote    # a client that plays things rather than curates them
EMBYFIN_TOOLSETS=audit              # detection alone, a family with nothing that writes
EMBYFIN_TOOLSETS=core,item,show     # core plus two whole families
```

## Seeing what would load

`embyfin-mcp tools` prints what the current flags would load, grouped by toolset. It needs no server.

```sh
embyfin-mcp tools                   # the default set
embyfin-mcp tools --toolsets all    # every tool that reads
embyfin-mcp tools --toolsets all --enable-write --enable-delete   # every tool
embyfin-mcp tools -q                # names only
```

## Allow and deny lists

`--allow-tools` and `--deny-tools` take comma-separated tool names, or patterns with a leading or trailing `*`.

- **An allow list with no toolsets** is the whole of what loads: only the tools it names.
- **An allow list beside toolsets** adds to them: the sets, and the tools named as well.
- **A deny list** takes tools out of whatever was asked for, which is how a set is narrowed.
- **`essential`** is a ready-made allow list: `library_list`, `library_items`, `item_get`, `user_next_up` and `item_set_state`.

```sh
EMBYFIN_ALLOW_TOOLS=essential                      # exactly those five
EMBYFIN_ALLOW_TOOLS=library_*,item_get,user_*      # every library_ and user_ tool, and item_get
EMBYFIN_ALLOW_TOOLS=audit_*                        # the audits alone
EMBYFIN_TOOLSETS=curation EMBYFIN_ALLOW_TOOLS=task_list,task_run   # curation, and two tools from admin as well; task_run needs EMBYFIN_ENABLE_WRITE
EMBYFIN_TOOLSETS=curation EMBYFIN_DENY_TOOLS=audit_*   # curation without its audits
EMBYFIN_DENY_TOOLS=*_delete,session_*
```

A pattern that matches no tool stops the server from starting and names the pattern, so a typo cannot silently hide a tool.

## Writing and deleting

Neither list gets a tool past these switches.

- With no switch a session loads only the 73 read tools.
- The 36 write tools load only with `--enable-write`.
- The fourteen tools that delete load only with `--enable-delete` beside it. They are listed in [tools.md](tools.md#deleting).
- `--ask` loads nothing more. It asks the person before each call of a write or delete tool the other switches loaded, and needs `--enable-write`. See [configuration.md](configuration.md#asking-first).
