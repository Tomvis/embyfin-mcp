package embyfin

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/jf/12.1.0/jf"
)

// ErrBackupsOnJellyfin is what the backup calls answer on Emby, whose backups are its Backup & Restore plugin's: made by the plugin's task, kept
// where its dashboard says and restored there, with nothing to make one over the API.
var ErrBackupsOnJellyfin = errors.New("backups are listed, made and restored on Jellyfin alone: Emby's are its Backup & Restore plugin's, made by the task Emby Server Backup and restored in its dashboard")

// Backup is one backup Jellyfin keeps: a file in its own backups folder.
type Backup struct {
	// File is the file's name, which names the backup to RestoreBackup, and Path where the server keeps it
	File, Path    string
	Created       string
	ServerVersion string
	// what it holds: the database is the accounts, the libraries' items and everyone's watch state
	Database, Metadata, Subtitles, Trickplay bool
}

func backupFromJF(m *jf.BackupManifestDto) Backup {
	b := Backup{File: path.Base(strings.ReplaceAll(m.Path, `\`, "/")), Path: m.Path, Created: jfDate(m.DateCreated), ServerVersion: m.ServerVersion}
	if o := m.Options; o != nil {
		b.Database, b.Metadata, b.Subtitles, b.Trickplay = isTrue(o.Database), isTrue(o.Metadata), isTrue(o.Subtitles), isTrue(o.Trickplay)
	}

	return b
}

func isTrue(b *bool) bool { return b != nil && *b }

// Backups lists the backups Jellyfin keeps, newest first.
func (c *Client) Backups(ctx context.Context) ([]Backup, error) {
	if c.isEmby() {
		return nil, ErrBackupsOnJellyfin
	}
	res, err := c.jf.Backup.ListBackups(ctx)
	if err != nil {
		return nil, err
	}
	backups := make([]Backup, 0, len(res.Answer))
	for i := range res.Answer {
		backups = append(backups, backupFromJF(&res.Answer[i]))
	}
	slices.SortStableFunc(backups, func(a, b Backup) int { return strings.Compare(b.Created, a.Created) })

	return backups, nil
}

// CreateBackup has Jellyfin make a backup of its database, with its metadata, subtitles and trickplay images as asked, and answers with it once it is
// written. Jellyfin names the file by the second, so a backup made within a second of another replaces it (seen on 12.4).
func (c *Client) CreateBackup(ctx context.Context, metadata, subtitles, trickplay bool) (Backup, error) {
	if c.isEmby() {
		return Backup{}, ErrBackupsOnJellyfin
	}
	res, err := c.jf.Backup.CreateBackup(ctx, jf.BackupOptionsDto{Database: new(true), Metadata: &metadata, Subtitles: &subtitles, Trickplay: &trickplay})
	if err != nil {
		return Backup{}, err
	}
	if res.Answer == nil {
		return Backup{}, errors.New("the server took the ask and did not say what backup it made")
	}

	return backupFromJF(res.Answer), nil
}

// RestoreBackup has Jellyfin put back a backup, by its file's name: the server takes the ask, goes away for a few seconds and comes back with what
// the backup holds in place of what it had, so everything since the backup is lost. A key made before the backup still reads the server after (seen
// on 12.4). A file it does not keep is refused.
func (c *Client) RestoreBackup(ctx context.Context, file string) error {
	if c.isEmby() {
		return ErrBackupsOnJellyfin
	}
	_, err := c.jf.Backup.StartRestoreBackup(ctx, jf.BackupRestoreRequestDto{ArchiveFileName: file})

	return err
}
