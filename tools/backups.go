package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
)

// backupRow is one backup the server keeps.
type backupRow struct {
	File          string   `json:"file"                     jsonschema:"the file's name, which is what server_backup_restore takes"`
	Path          string   `json:"path"                     jsonschema:"where the server keeps it"`
	Created       string   `json:"created"`
	ServerVersion string   `json:"server_version,omitempty" jsonschema:"the version of the server that made it"`
	Holds         []string `json:"holds"                    jsonschema:"what is in it: database (accounts, the libraries' items, watch state), metadata, subtitles, trickplay"`
}

func backupRowOf(b *embyfin.Backup) backupRow {
	row := backupRow{File: b.File, Path: b.Path, Created: b.Created, ServerVersion: b.ServerVersion, Holds: []string{}}
	for name, held := range map[string]bool{"database": b.Database, "metadata": b.Metadata, "subtitles": b.Subtitles, "trickplay": b.Trickplay} {
		if held {
			row.Holds = append(row.Holds, name)
		}
	}
	slices.Sort(row.Holds)

	return row
}

// registerBackupTools adds the tools that list, make and restore Jellyfin's backups.
func registerBackupTools(r *registry) {
	client := r.client

	type listOut struct {
		Backups []backupRow `json:"backups" jsonschema:"newest first"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_backups",
		Description: "The backups the server keeps, newest first, with what each holds, on Jellyfin: the files in its own backups folder, which server_backup_create adds to. Emby's backups are its Backup & Restore plugin's - made by the task Emby Server Backup (task_run), kept and restored where its dashboard says - and are not listed here.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, listOut, error) {
		backups, err := client.Backups(ctx)
		if err != nil {
			return nil, listOut{}, err
		}

		out := listOut{Backups: make([]backupRow, 0, len(backups))}
		for i := range backups {
			out.Backups = append(out.Backups, backupRowOf(&backups[i]))
		}

		return nil, out, nil
	})

	type createIn struct {
		Metadata  bool `json:"metadata,omitempty"  jsonschema:"also the metadata and pictures the server keeps in its own folder; much bigger"`
		Subtitles bool `json:"subtitles,omitempty" jsonschema:"also the subtitles the server keeps in its own folder"`
		Trickplay bool `json:"trickplay,omitempty" jsonschema:"also the trickplay images; bigger still"`
	}
	type createOut struct {
		Backup backupRow `json:"backup"`
		Note   string    `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "server_backup_create",
		Description: "Make a backup of the server now, on Jellyfin: its database - the accounts, the libraries' items, everyone's watch state - written to a file in the server's own backups folder, with its metadata, subtitles and trickplay images too when asked. The call answers once the file is written, which takes longer the more it holds. It backs up the server's own data and no media file. Jellyfin names the file by the second, so a backup made within a second of another replaces it, which note says. Nothing here deletes a backup: old ones are removed on the server's disk.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, createOut, error) {
		had, err := client.Backups(ctx)
		if err != nil {
			return nil, createOut{}, err
		}
		made, err := client.CreateBackup(ctx, in.Metadata, in.Subtitles, in.Trickplay)
		if err != nil {
			return nil, createOut{}, err
		}

		out := createOut{Backup: backupRowOf(&made)}
		if slices.ContainsFunc(had, func(b embyfin.Backup) bool { return b.Path == made.Path }) {
			out.Note = "made within a second of the last backup, whose file this one replaced"
		}

		return nil, out, nil
	})

	type restoreIn struct {
		File       string `json:"file"                   jsonschema:"the backup's file name, as server_backups lists it"`
		Confirm    bool   `json:"confirm,omitempty"      jsonschema:"must be true to restore; without it the call says what would be lost"`
		EvenIfBusy bool   `json:"even_if_busy,omitempty" jsonschema:"restore although something is playing or a task is running: left out, the call is refused with what is"`
	}
	type restoreOut struct {
		Restored      backupRow `json:"restored"`
		Back          bool      `json:"back"                     jsonschema:"the server was seen to go away and come back"`
		ServerVersion string    `json:"server_version,omitempty"`
		TookSeconds   int       `json:"took_seconds,omitempty"   jsonschema:"from the ask until the server answered again"`
		Note          string    `json:"note"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "server_backup_restore",
		Description: "Put a backup back, on Jellyfin, which cannot be undone: the server restarts with what the backup holds in place of what it has, so everything since the backup was made is lost - accounts made, passwords changed, what was watched, items added and edits to them. Every stream and running task ends. Make a backup of how things are first with server_backup_create, which is the only way back. While anything is playing or a task is running the call is refused unless even_if_busy is set, and without confirm=true it says what the backup is and changes nothing. The call waits for the server to come back, a few seconds on a small one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in restoreIn) (*mcp.CallToolResult, restoreOut, error) {
		file := strings.TrimSpace(in.File)
		if file == "" {
			return nil, restoreOut{}, errors.New("give the backup's file name, as server_backups lists it: nothing was changed")
		}
		backups, err := client.Backups(ctx)
		if err != nil {
			return nil, restoreOut{}, err
		}
		at := slices.IndexFunc(backups, func(b embyfin.Backup) bool { return b.File == file || b.Path == file })
		if at < 0 {
			return nil, restoreOut{}, fmt.Errorf("the server keeps no backup named %q: server_backups lists them. Nothing was changed", file)
		}
		backup := backups[at]
		if !backup.Database {
			return nil, restoreOut{}, fmt.Errorf("%s holds no database, so there is nothing of the server's in it to put back: nothing was changed", backup.File)
		}
		if _, err := beforeRestart(ctx, client, in.EvenIfBusy); err != nil {
			return nil, restoreOut{}, err
		}
		if !in.Confirm {
			return nil, restoreOut{}, fmt.Errorf("refusing to restore %s, made %s, without confirm=true: nothing was changed. It would delete everything the server has taken in since then - accounts, watch state, items and edits - and restart the server, which cannot be undone", backup.File, backup.Created)
		}

		start := time.Now()
		if err := client.RestoreBackup(ctx, backup.File); err != nil {
			return nil, restoreOut{}, fmt.Errorf("the server did not take the restore: %w", err)
		}
		out := restoreOut{Restored: backupRowOf(&backup)}
		now, gone, err := r.awaitRestart(ctx)
		if err != nil {
			return nil, restoreOut{}, err
		}
		switch {
		case now != nil:
			out.Back, out.ServerVersion, out.TookSeconds = true, now.Version, int(time.Since(start).Seconds())
			out.Note = "the server went away and is back with what the backup holds"
		case gone:
			out.Note = "the server went away and was not back before this gave up waiting: server_info says when it is"
		default:
			out.Note = "the server took the restore and was not seen to go away and come back before this gave up waiting: server_info says whether it is up"
		}

		return nil, out, nil
	})
}
