package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// subtitleTrack is one subtitle of an item as item_subtitle_delete names it.
type subtitleTrack struct {
	Index    int    `json:"index"`
	Language string `json:"language,omitempty"`
	File     string `json:"file,omitempty"     jsonschema:"the subtitle file beside the media; absent for a track inside the video file"`
}

// subtitleTracks are the subtitles in a file's streams: Emby holds a song's lyrics file as one too.
func subtitleTracks(src *embyfin.MediaSource) []subtitleTrack {
	tracks := []subtitleTrack{}
	for i := range src.MediaStreams {
		if s := &src.MediaStreams[i]; s.Type == "Subtitle" {
			tracks = append(tracks, subtitleTrack{Index: s.Index, Language: s.Language, File: s.Path})
		}
	}

	return tracks
}

// tracksText names the tracks in a sentence, for a refusal.
func tracksText(tracks []subtitleTrack) string {
	if len(tracks) == 0 {
		return "it has no subtitles"
	}
	parts := make([]string, 0, len(tracks))
	for _, t := range tracks {
		where := "inside the video file"
		if t.File != "" {
			where = t.File
		}
		parts = append(parts, fmt.Sprintf("%d (%s, %s)", t.Index, cmp.Or(t.Language, "no language"), where))
	}

	return "its subtitles are " + strings.Join(parts, "; ")
}

func registerMediaDeleteTools(r *registry) {
	registerSubtitleDelete(r)
	registerArtworkDelete(r)
}

func registerSubtitleDelete(r *registry) {
	client := r.client

	type in struct {
		ID      string `json:"id"                jsonschema:"the id of the film, episode or song, or of one version of it"`
		Index   *int   `json:"index,omitempty"   jsonschema:"the subtitle's index among the file's streams; a call without it lists them and deletes nothing"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true to delete; without it the call says what it would delete"`
	}
	type out struct {
		Deleted   string          `json:"deleted"            jsonschema:"the subtitle file the server deleted: gone from disk"`
		Language  string          `json:"language,omitempty"`
		Remaining []subtitleTrack `json:"remaining"          jsonschema:"the subtitles the item still has, under the indexes they have now"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "item_subtitle_delete",
		Description: "Delete one subtitle of a film, episode or song: the subtitle FILE beside the media, which the server deletes from disk and cannot bring back (seen on Emby 4.10 and Jellyfin 12.4). Only a subtitle held in a file of its own is deleted; a track inside the video file is refused, since nothing here rewrites a video. Without confirm=true it deletes nothing and names the file it would delete; with no index it lists the item's subtitles. On Emby a song's lyrics file is a subtitle of the song and is deleted this way; on Jellyfin use item_lyrics_delete. The indexes of the subtitles left may change, and the answer lists them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		it, _, err := client.ItemByIDOrVersion(ctx, strings.TrimSpace(in.ID))
		if err != nil {
			return nil, out{}, err
		}
		src := it.OwnSource()
		if src == nil {
			return nil, out{}, fmt.Errorf("%s (id %s) has no file of its own to hold a subtitle: give the id of a film, an episode, a song, or one version of it", it.Name, it.ID)
		}
		tracks := subtitleTracks(src)
		if in.Index == nil {
			return nil, out{}, fmt.Errorf("give the index of the subtitle to delete: for %s (id %s) %s. Nothing was deleted", it.Name, it.ID, tracksText(tracks))
		}
		at := slices.IndexFunc(tracks, func(t subtitleTrack) bool { return t.Index == *in.Index })
		switch {
		case at < 0:
			return nil, out{}, fmt.Errorf("%s (id %s) has no subtitle at index %d: %s. Nothing was deleted", it.Name, it.ID, *in.Index, tracksText(tracks))
		case tracks[at].File == "":
			return nil, out{}, fmt.Errorf("the subtitle at index %d of %s (id %s) is inside the video file, which nothing here rewrites: only a subtitle held in a file of its own is deleted. Nothing was deleted", *in.Index, it.Name, it.ID)
		case !in.Confirm:
			return nil, out{}, fmt.Errorf("refusing to delete a subtitle of %s (id %s) without confirm=true: nothing was changed. It would delete the file %s from disk, which cannot be undone", it.Name, it.ID, tracks[at].File)
		}

		if err := client.DeleteSubtitle(ctx, it.ID, src.SourceID, *in.Index); err != nil {
			return nil, out{}, err
		}

		// the item lists the track for a moment after the file is gone
		gone := tracks[at]
		for range 20 {
			after, _, err := client.ItemByIDOrVersion(ctx, it.ID)
			if err != nil {
				return nil, out{}, fmt.Errorf("the server took the delete of %s, and the item could not be read again to check it: %w", gone.File, err)
			}
			left := []subtitleTrack{}
			if own := after.OwnSource(); own != nil {
				left = subtitleTracks(own)
			}
			if !slices.ContainsFunc(left, func(t subtitleTrack) bool { return t.File == gone.File }) {
				return nil, out{Deleted: gone.File, Language: gone.Language, Remaining: left}, nil
			}
			if err := r.pause(ctx); err != nil {
				return nil, out{}, err
			}
		}

		return nil, out{}, fmt.Errorf("the server answered yes, and %s (id %s) still lists the subtitle %s: read it again with item_get", it.Name, it.ID, gone.File)
	})
}

func registerArtworkDelete(r *registry) {
	client := r.client

	type in struct {
		ID      string `json:"id"                jsonschema:"the library item id"`
		Type    string `json:"type"              jsonschema:"the image to delete, as item_artwork names it: Primary (the poster), Backdrop, Logo, Thumb, Banner, Art, Disc"`
		Index   int    `json:"index,omitempty"   jsonschema:"which backdrop, counting from 0; other types hold one image"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true to delete; without it the call says what it would delete"`
	}
	type out struct {
		Deleted   embyfin.ImageInfo   `json:"deleted"   jsonschema:"the image the server deleted; a file at its path is gone from disk"`
		Remaining []embyfin.ImageInfo `json:"remaining" jsonschema:"the images the item still has"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "item_artwork_delete",
		Description: "Delete one image of an item: its poster, a backdrop, its logo. The server deletes the image's FILE, the one beside the media too - a film's poster.jpg in its folder - and that cannot be undone (seen on Emby 4.10 and Jellyfin 12.4); item_artwork_set or item_refresh can fetch an image from a provider again, never one made by hand. Without confirm=true it deletes nothing and names the image and its file. The backdrops after a deleted one move down by one. Both servers answer yes for an image the item does not have, so that is checked first and refused.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		it, _, err := client.ItemByIDOrVersion(ctx, strings.TrimSpace(in.ID))
		if err != nil {
			return nil, out{}, err
		}
		if strings.TrimSpace(in.Type) == "" {
			return nil, out{}, errors.New("give the type of the image to delete, as item_artwork names it: nothing was deleted")
		}
		images, err := client.Images(ctx, it.ID)
		if err != nil {
			return nil, out{}, err
		}
		at := slices.IndexFunc(images, func(i embyfin.ImageInfo) bool {
			return strings.EqualFold(i.ImageType, strings.TrimSpace(in.Type)) && i.Index == in.Index
		})
		if at < 0 {
			has := make([]string, 0, len(images))
			for _, i := range images {
				has = append(has, fmt.Sprintf("%s %d", i.ImageType, i.Index))
			}

			return nil, out{}, fmt.Errorf("%s (id %s) has no %s image at index %d: it has %s. Nothing was deleted", it.Name, it.ID, in.Type, in.Index, cmp.Or(strings.Join(has, ", "), "no images"))
		}
		image := images[at]
		if !in.Confirm {
			return nil, out{}, fmt.Errorf("refusing to delete the %s image of %s (id %s) without confirm=true: nothing was changed. It would delete %s, which cannot be undone", image.ImageType, it.Name, it.ID, cmp.Or(image.Path, "an image the server names no file for"))
		}

		if err := client.DeleteImage(ctx, it.ID, image.ImageType, image.Index); err != nil {
			return nil, out{}, err
		}

		of := func(list []embyfin.ImageInfo) int {
			n := 0
			for _, i := range list {
				if i.ImageType == image.ImageType {
					n++
				}
			}

			return n
		}
		left, err := client.Images(ctx, it.ID)
		if err != nil {
			return nil, out{}, fmt.Errorf("the server took the delete, and the item's images could not be read again to check it: %w", err)
		}
		if of(left) >= of(images) {
			return nil, out{}, fmt.Errorf("the server answered yes, and %s (id %s) has as many %s images as before: read them with item_artwork", it.Name, it.ID, image.ImageType)
		}
		if left == nil {
			left = []embyfin.ImageInfo{}
		}

		return nil, out{Deleted: image, Remaining: left}, nil
	})
}
