package embyfin

import (
	"context"
	"errors"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/jf/12.1.0/jf"
)

// ErrLyricsOnJellyfin is what the lyrics calls answer on Emby, which holds a song's lyrics file as a subtitle stream of the song.
var ErrLyricsOnJellyfin = errors.New("lyrics are read and changed on Jellyfin alone: Emby holds a song's lyrics file as a subtitle track of the song")

// LyricLine is one line of a song's lyrics. Start is when it is sung, in ticks of 100ns, for lyrics that are timed.
type LyricLine struct {
	Text  string
	Start int64
	Timed bool
}

// Lyrics reads a song's lyrics, nil for a song that has none.
func (c *Client) Lyrics(ctx context.Context, itemID string) ([]LyricLine, error) {
	if c.isEmby() {
		return nil, ErrLyricsOnJellyfin
	}

	var answer struct {
		Lyrics []struct {
			Text  string `json:"Text"`
			Start *int64 `json:"Start"`
		} `json:"Lyrics"`
	}
	err := c.document(ctx, "/Audio/"+itemID+"/Lyrics", "the song's lyrics", &answer)
	switch {
	case IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	}

	lines := make([]LyricLine, 0, len(answer.Lyrics))
	for _, l := range answer.Lyrics {
		line := LyricLine{Text: l.Text, Timed: l.Start != nil}
		if l.Start != nil {
			line.Start = *l.Start
		}
		lines = append(lines, line)
	}

	return lines, nil
}

// SetLyrics gives a song lyrics: the text of an .lrc file when timed, each line led by its time, or plain lines. Jellyfin keeps them in a file in its
// own store and not beside the media, writes over lyrics of the same kind it holds there, and keeps timed and plain side by side, reading the timed
// (seen on 12.4).
func (c *Client) SetLyrics(ctx context.Context, itemID, text string, timed bool) error {
	if c.isEmby() {
		return ErrLyricsOnJellyfin
	}
	name := "lyrics.txt"
	if timed {
		name = "lyrics.lrc"
	}
	_, err := c.jf.Lyric.UploadLyrics(ctx, jf.ItemID(itemID), strings.NewReader(text), "text/plain", name)

	return err
}

// DeleteLyrics deletes a song's lyrics file, the one beside the media too, and answers yes for a song that has none (seen on Jellyfin 12.4). A song
// holding timed and plain lyrics loses one file a call.
func (c *Client) DeleteLyrics(ctx context.Context, itemID string) error {
	if c.isEmby() {
		return ErrLyricsOnJellyfin
	}
	_, err := c.jf.Lyric.DeleteLyrics(ctx, jf.ItemID(itemID))

	return err
}
