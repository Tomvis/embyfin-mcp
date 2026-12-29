package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// versionFile is one file of a film held in several.
type versionFile struct {
	ID    string `json:"id"              jsonschema:"the id the server holds this file under, which opens the film too"`
	Label string `json:"label,omitempty" jsonschema:"the server's label for the version"`
	Path  string `json:"path"`
}

func versionFiles(sources []embyfin.MediaSource) []versionFile {
	files := make([]versionFile, 0, len(sources))
	for i := range sources {
		files = append(files, versionFile{ID: sources[i].ItemID, Label: sources[i].Name, Path: sources[i].Path})
	}

	return files
}

// differentFilms says why two films are not one, by an id both hold from one provider and hold differently. Films with no such id in common are taken
// at the caller's word.
func differentFilms(a, b *embyfin.Item) (string, bool) {
	for _, p := range metadataProviders {
		if x, y := providerID(a, p), providerID(b, p); x != "" && y != "" && x != y {
			return fmt.Sprintf("%s (id %s) and %s (id %s) are different films by their %s ids, %s and %s", a.Name, a.ID, b.Name, b.ID, p, x, y), true
		}
	}

	return "", false
}

func registerVersionEditTools(r *registry) {
	client := r.client

	type mergeIn struct {
		IDs []string `json:"ids" jsonschema:"the ids of two films or more, each a film of its own now"`
	}
	type mergeOut struct {
		Name     string        `json:"name"`
		Versions []versionFile `json:"versions"       jsonschema:"every file the film is now held in"`
		Note     string        `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "item_versions_merge",
		Description: "Have the server show two films or more as one film with several versions: the 4K and the 1080p copy of one film, held in two folders or two libraries. No file is moved or changed, and item_versions_split undoes it. Only films are merged, and only films that are the same one: two holding different ids from one provider (tmdb, imdb) are refused, which is a wrong match to fix with item_identify first. Each id still opens the film afterwards, with every version. Copies merged across two libraries are still listed by each library, and a search of the whole server lists the film once, under an id of the server's choosing. A scan keeps the merge (all seen on Emby 4.10 and Jellyfin 12.4). Both servers already show the files of one film in one folder as one, and Emby films that share a TMDB id in one library, with nothing asked.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mergeIn) (*mcp.CallToolResult, mergeOut, error) {
		var ids []string
		for _, id := range in.IDs {
			if id = strings.TrimSpace(id); id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if len(ids) < 2 {
			return nil, mergeOut{}, errors.New("give the ids of two films or more to merge: nothing was changed")
		}

		films := make([]*embyfin.Item, 0, len(ids))
		for _, id := range ids {
			it, _, err := client.ItemByIDOrVersion(ctx, id)
			if err != nil {
				return nil, mergeOut{}, fmt.Errorf("%w: nothing was merged", err)
			}
			if it.Type != "Movie" {
				return nil, mergeOut{}, fmt.Errorf("%s (id %s) is a %s, and only films are merged here: nothing was merged", it.Name, it.ID, it.Type)
			}
			if len(films) > 0 {
				if why, other := differentFilms(films[0], it); other {
					return nil, mergeOut{}, fmt.Errorf("%s: nothing was merged. Fix the wrong match with item_identify first", why)
				}
			}
			films = append(films, it)
		}

		if err := client.MergeVersions(ctx, ids); err != nil {
			return nil, mergeOut{}, err
		}

		after, _, err := client.ItemByIDOrVersion(ctx, ids[0])
		if err != nil {
			return nil, mergeOut{}, fmt.Errorf("the server took the merge, and the film could not be read again to check it: %w", err)
		}
		sources, err := client.VersionsOf(ctx, after)
		if err != nil {
			return nil, mergeOut{}, fmt.Errorf("the server took the merge, and the film's versions could not be read to check it: %w", err)
		}
		out := mergeOut{Name: after.Name, Versions: versionFiles(sources)}
		for _, id := range ids {
			if !slices.ContainsFunc(sources, func(s embyfin.MediaSource) bool { return s.ItemID == id }) {
				return nil, mergeOut{}, fmt.Errorf("the server answered yes, and %s is not held as a version of %s (id %s), which has %d: read both with item_get", id, after.Name, after.ID, len(sources))
			}
		}

		return nil, out, nil
	})

	type splitIn struct {
		ID string `json:"id" jsonschema:"the id of a film held in several files, or of one of its versions"`
	}
	type splitOut struct {
		Name  string        `json:"name"`
		Was   []versionFile `json:"was"                      jsonschema:"the versions the film was held in, to merge again by"`
		Still []versionFile `json:"still_together,omitempty" jsonschema:"the versions the server still shows as one film, when it kept some together"`
		Note  string        `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "item_versions_split",
		Description: "Have the server show each version of a film as a film of its own again: the opposite of item_versions_merge, and how two different films the server took for one are set apart. No file is moved or changed. Every version is set apart at once; merge the ones that belong together again. Emby splits files that share a folder too, and a scan does not put those back (seen on 4.10). Jellyfin holds the files of one film in one folder as one whatever is asked (seen on 12.4): for those nothing changes, which the answer says, and the way to part them is to move a file into a folder of its own and scan.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in splitIn) (*mcp.CallToolResult, splitOut, error) {
		it, _, err := client.ItemByIDOrVersion(ctx, strings.TrimSpace(in.ID))
		if err != nil {
			return nil, splitOut{}, err
		}
		before, err := client.VersionsOf(ctx, it)
		if err != nil {
			return nil, splitOut{}, err
		}
		if len(before) < 2 {
			return nil, splitOut{}, fmt.Errorf("%s (id %s) is held in one file: there is nothing to split", it.Name, it.ID)
		}

		if err := client.SplitVersions(ctx, it.ID); err != nil {
			return nil, splitOut{}, err
		}

		out := splitOut{Name: it.Name, Was: versionFiles(before)}
		after, _, err := client.ItemByIDOrVersion(ctx, it.ID)
		if err != nil {
			return nil, splitOut{}, fmt.Errorf("the server took the split, and the film could not be read again to check it: %w", err)
		}
		left, err := client.VersionsOf(ctx, after)
		if err != nil {
			return nil, splitOut{}, fmt.Errorf("the server took the split, and the film's versions could not be read to check it: %w", err)
		}
		switch {
		case len(left) >= len(before):
			return nil, splitOut{}, fmt.Errorf("the server answered yes and still shows %s (id %s) in %d files: nothing was changed. Jellyfin holds the files of one film in one folder as one; move a file into a folder of its own and scan to part them", it.Name, it.ID, len(left))
		case len(left) > 1:
			out.Still = versionFiles(left)
			out.Note = "the server still shows some of the versions as one film: files that share a folder, on Jellyfin, stay together"
		}

		return nil, out, nil
	})
}
