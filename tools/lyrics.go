package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// lyricTime is the time an .lrc line starts with: [01:23.45].
var lyricTime = regexp.MustCompile(`(?m)^\s*\[\d{1,3}:\d{2}(?:[.:]\d{1,3})?\]`)

// lyricsFile is the file a Jellyfin song's lyrics are read from, as its streams name it: empty for a song with none.
func lyricsFile(it *embyfin.Item) string {
	for i := range it.MediaSources {
		for j := range it.MediaSources[i].MediaStreams {
			if s := &it.MediaSources[i].MediaStreams[j]; s.Type == "Lyric" {
				return s.Path
			}
		}
	}

	return ""
}

// song reads the item a lyrics tool was given, which has to be a song.
func song(ctx context.Context, client *embyfin.Client, id string) (*embyfin.Item, error) {
	it, err := client.ItemByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if it.Type != "Audio" {
		return nil, fmt.Errorf("%s (id %s) is a %s, and only a song has lyrics", it.Name, it.ID, it.Type)
	}

	return it, nil
}

func registerLyricsTools(r *registry) {
	client := r.client

	type lineOut struct {
		Text   string  `json:"text"`
		StartS float64 `json:"start_s" jsonschema:"when the line is sung, in seconds; 0 on every line of lyrics that are not timed"`
	}
	type getIn struct {
		ID string `json:"id" jsonschema:"the song's id"`
	}
	type getOut struct {
		Name  string    `json:"name"`
		Timed bool      `json:"timed"          jsonschema:"each line carries the time it is sung"`
		File  string    `json:"file,omitempty" jsonschema:"the file the server reads the lyrics from: beside the song, or in the server's own store"`
		Lines []lineOut `json:"lines"          jsonschema:"empty for a song with no lyrics"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "item_lyrics",
		Description: "A song's lyrics, line by line, with the time each is sung when they are timed, and the file they are read from. Jellyfin only: Emby holds a song's lyrics file as a subtitle track of the song, which item_get lists. A song with no lyrics answers with no lines.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, getOut, error) {
		it, err := song(ctx, client, in.ID)
		if err != nil {
			return nil, getOut{}, err
		}
		lines, err := client.Lyrics(ctx, it.ID)
		if err != nil {
			return nil, getOut{}, err
		}

		out := getOut{Name: it.Name, File: lyricsFile(it), Lines: make([]lineOut, 0, len(lines))}
		for _, l := range lines {
			out.Timed = out.Timed || l.Timed
			out.Lines = append(out.Lines, lineOut{Text: l.Text, StartS: float64(l.Start) / ticksPerSecond})
		}

		return nil, out, nil
	})

	type setIn struct {
		ID   string `json:"id"   jsonschema:"the song's id"`
		Text string `json:"text" jsonschema:"the lyrics: plain lines, or the text of an .lrc file, each line led by its time as [mm:ss.xx]"`
	}
	type setOut struct {
		Name  string `json:"name"`
		Timed bool   `json:"timed"          jsonschema:"the text was taken as timed lyrics"`
		Lines int    `json:"lines"          jsonschema:"how many lines the server reads back"`
		File  string `json:"file,omitempty" jsonschema:"where the server keeps them"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "item_lyrics_set",
		Description: "Give a song lyrics, on Jellyfin: plain lines, or timed ones as the text of an .lrc file, told apart by a time such as [00:12.50] at the start of a line. The server keeps them in a file in its own store, not beside the song (seen on 12.4). A song that has lyrics already is refused, a file beside it included: delete those first with item_lyrics_delete, since the server would otherwise hold two and read one. Emby has no call for this: put an .lrc file beside the song and scan.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in setIn) (*mcp.CallToolResult, setOut, error) {
		it, err := song(ctx, client, in.ID)
		if err != nil {
			return nil, setOut{}, err
		}
		if strings.TrimSpace(in.Text) == "" {
			return nil, setOut{}, errors.New("give the lyrics as text: nothing was changed. item_lyrics_delete takes a song's lyrics away")
		}
		held, err := client.Lyrics(ctx, it.ID)
		if err != nil {
			return nil, setOut{}, err
		}
		if len(held) > 0 {
			return nil, setOut{}, fmt.Errorf("%s (id %s) has lyrics already, read from %s: delete them first with item_lyrics_delete. Nothing was changed", it.Name, it.ID, cmp.Or(lyricsFile(it), "a file the server does not name"))
		}

		timed := lyricTime.MatchString(in.Text)
		if err := client.SetLyrics(ctx, it.ID, in.Text, timed); err != nil {
			return nil, setOut{}, err
		}

		// the song lists its lyrics a moment after the server has the file
		out := setOut{Name: it.Name, Timed: timed}
		for range 20 {
			lines, err := client.Lyrics(ctx, it.ID)
			if err != nil {
				return nil, setOut{}, fmt.Errorf("the server took the lyrics, and they could not be read back to check them: %w", err)
			}
			if after, err := client.ItemByID(ctx, it.ID); err == nil && len(lines) > 0 && lyricsFile(after) != "" {
				out.Lines, out.File = len(lines), lyricsFile(after)

				return nil, out, nil
			}
			if err := r.pause(ctx); err != nil {
				return nil, setOut{}, err
			}
		}

		return nil, setOut{}, fmt.Errorf("the server answered yes, and %s (id %s) still reads as having no lyrics: read it again with item_lyrics", it.Name, it.ID)
	})

	type deleteIn struct {
		ID      string `json:"id"                jsonschema:"the song's id"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true to delete; without it the call says what it would delete"`
	}
	type deleteOut struct {
		Name    string `json:"name"`
		Deleted string `json:"deleted"        jsonschema:"the lyrics file the server deleted: gone from disk"`
		Note    string `json:"note,omitempty"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "item_lyrics_delete",
		Description: "Delete a song's lyrics, on Jellyfin: the lyrics FILE, the one beside the song too, which the server deletes from disk and cannot bring back (seen on 12.4). Without confirm=true it deletes nothing and names the file. A song holding timed and plain lyrics loses one file a call, and the answer says when lyrics are left. On Emby a song's lyrics file is a subtitle of the song: item_subtitle_delete deletes it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in deleteIn) (*mcp.CallToolResult, deleteOut, error) {
		it, err := song(ctx, client, in.ID)
		if err != nil {
			return nil, deleteOut{}, err
		}
		held, err := client.Lyrics(ctx, it.ID)
		if err != nil {
			return nil, deleteOut{}, err
		}
		file := lyricsFile(it)
		switch {
		case len(held) == 0 && file == "":
			return nil, deleteOut{}, fmt.Errorf("%s (id %s) has no lyrics: nothing was deleted", it.Name, it.ID)
		case !in.Confirm:
			return nil, deleteOut{}, fmt.Errorf("refusing to delete the lyrics of %s (id %s) without confirm=true: nothing was changed. It would delete the file %s from disk, which cannot be undone", it.Name, it.ID, cmp.Or(file, "the server reads them from"))
		}

		if err := client.DeleteLyrics(ctx, it.ID); err != nil {
			return nil, deleteOut{}, err
		}

		out := deleteOut{Name: it.Name, Deleted: file}
		for range 20 {
			after, err := client.ItemByID(ctx, it.ID)
			if err != nil {
				return nil, deleteOut{}, fmt.Errorf("the server took the delete, and the song could not be read again to check it: %w", err)
			}
			switch left := lyricsFile(after); {
			case left == "":
				return nil, out, nil
			case left != file:
				out.Note = "the song still has lyrics, read from " + left + ": call again to delete those too"

				return nil, out, nil
			}
			if err := r.pause(ctx); err != nil {
				return nil, deleteOut{}, err
			}
		}

		return nil, deleteOut{}, fmt.Errorf("the server answered yes, and %s (id %s) still lists its lyrics file %s: read it again with item_lyrics", it.Name, it.ID, file)
	})
}
