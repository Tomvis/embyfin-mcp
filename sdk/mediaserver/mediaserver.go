// Package mediaserver holds what is the same about Emby and Jellyfin, which forked from it, for the packages that talk to each.
package mediaserver

import (
	"net/http"

	"github.com/katbyte/pandorest/client"
)

// Note is what a refusal most often means on a server of the caller's own.
func Note(f client.Failure) string {
	switch f.StatusCode {
	case http.StatusUnauthorized:
		return "API key rejected; check the token"
	case http.StatusForbidden:
		return "the API key's user lacks permission for this; most write operations need an administrator"
	}

	return ""
}

// TypesFor is the item types a library of a kind holds, which is what its settings name fetchers for.
func TypesFor(collectionType string) []string {
	switch collectionType {
	case "movies":
		return []string{"Movie"}
	case "tvshows":
		return []string{"Series", "Season", "Episode"}
	case "music":
		return []string{"MusicArtist", "MusicAlbum", "Audio"}
	default:
		return []string{"Movie", "Series", "Season", "Episode", "MusicArtist", "MusicAlbum", "Audio", "Video"}
	}
}
