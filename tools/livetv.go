package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
)

// noChannels is said when Live TV lists nothing, since two different things leave it empty.
const noChannels = "the server lists no channels: Live TV has no tuner set up, or this is an Emby without Emby Premiere, which Live TV needs there"

// showing is one programme in the guide as an answer gives it.
type showing struct {
	ID            string `json:"id"                        jsonschema:"what livetv_record takes"`
	Name          string `json:"name"`
	EpisodeTitle  string `json:"episode_title,omitempty"`
	Season        *int   `json:"season,omitempty"`
	Episode       *int   `json:"episode,omitempty"`
	Channel       string `json:"channel,omitempty"`
	Start         string `json:"start"`
	End           string `json:"end"`
	Series        bool   `json:"series,omitempty"          jsonschema:"the guide says it is an episode of a series"`
	TimerID       string `json:"timer_id,omitempty"        jsonschema:"the recording already scheduled for this showing"`
	SeriesTimerID string `json:"series_timer_id,omitempty" jsonschema:"the series timer that covers it"`
}

func showingOf(p *embyfin.Programme) showing {
	return showing{ID: p.ID, Name: p.Name, EpisodeTitle: p.EpisodeTitle, Season: p.Season, Episode: p.Episode, Channel: p.ChannelName, Start: p.Start, End: p.End, Series: p.IsSeries, TimerID: p.TimerID, SeriesTimerID: p.SeriesTimerID}
}

// timerRow is one scheduled recording as an answer gives it.
type timerRow struct {
	ID          string `json:"id"                     jsonschema:"what livetv_timer_cancel takes"`
	Name        string `json:"name"`
	Channel     string `json:"channel,omitempty"`
	Start       string `json:"start,omitempty"`
	End         string `json:"end,omitempty"`
	Status      string `json:"status,omitempty"`
	Series      bool   `json:"series,omitempty"       jsonschema:"a series timer: it records every showing of the series, each as a timer of its own"`
	FromSeries  string `json:"from_series,omitempty"  jsonschema:"the series timer that made this one"`
	ProgrammeID string `json:"programme_id,omitempty"`
}

func timerRowOf(t *embyfin.Timer) timerRow {
	return timerRow{ID: t.ID, Name: t.Name, Channel: t.ChannelName, Start: t.Start, End: t.End, Status: t.Status, Series: t.Series, FromSeries: t.SeriesTimerID, ProgrammeID: t.ProgramID}
}

// registerLiveTVTools adds the tools for Live TV: its channels, its guide, what is set to record and what has been.
func registerLiveTVTools(r *registry) {
	client := r.client

	type channelRow struct {
		ID     string   `json:"id"`
		Number string   `json:"number,omitempty"`
		Name   string   `json:"name"`
		Now    *showing `json:"now,omitempty"    jsonschema:"what it is showing now, when the guide knows"`
	}
	type channelsOut struct {
		Channels []channelRow `json:"channels"`
		Note     string       `json:"note,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "livetv_channels",
		Description: "The Live TV channels, each with its number and what it is showing now. A server with no tuner lists none, and so does an Emby without Emby Premiere, which Live TV needs there; note says so. livetv_guide lists what is on later.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, channelsOut, error) {
		channels, err := client.Channels(ctx)
		if err != nil {
			return nil, channelsOut{}, err
		}

		out := channelsOut{Channels: make([]channelRow, 0, len(channels))}
		for i := range channels {
			row := channelRow{ID: channels[i].ID, Number: channels[i].Number, Name: channels[i].Name}
			if now := channels[i].Now; now != nil && now.Name != "" {
				s := showingOf(now)
				s.Channel = ""
				row.Now = &s
			}
			out.Channels = append(out.Channels, row)
		}
		if len(channels) == 0 {
			out.Note = noChannels
		}

		return nil, out, nil
	})

	type guideIn struct {
		Channel string `json:"channel,omitempty" jsonschema:"one channel, by name, number or id as livetv_channels lists them; left out, every channel"`
		Hours   int    `json:"hours,omitempty"   jsonschema:"how far ahead to look, default 24"`
		Limit   int    `json:"limit,omitempty"   jsonschema:"maximum rows, default 50"`
		Offset  int    `json:"offset,omitempty"  jsonschema:"rows to skip, for the next page"`
	}
	type guideOut struct {
		Programmes []showing `json:"programmes"       jsonschema:"soonest first, what is on now included"`
		Total      int       `json:"total"            jsonschema:"how many showings there are in the hours asked for"`
		Offset     int       `json:"offset,omitempty"`
		Note       string    `json:"note,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "livetv_guide",
		Description: "What the Live TV guide holds from now on, soonest first: each showing with its channel, start and end, its episode when the guide says, and the timer already set to record it. One channel or all, for the next 24 hours unless hours says otherwise, a page at a time. A showing's id is what livetv_record takes. The guide is only what the server last fetched: the task Refresh Guide fetches it again.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in guideIn) (*mcp.CallToolResult, guideOut, error) {
		channelID := ""
		if want := strings.TrimSpace(in.Channel); want != "" {
			channels, err := client.Channels(ctx)
			if err != nil {
				return nil, guideOut{}, err
			}
			at := slices.IndexFunc(channels, func(c embyfin.Channel) bool {
				return c.ID == want || c.Number == want || strings.EqualFold(c.Name, want)
			})
			if at < 0 {
				names := make([]string, 0, len(channels))
				for i := range channels {
					names = append(names, strings.TrimSpace(channels[i].Number+" "+channels[i].Name))
				}
				if len(names) == 0 {
					return nil, guideOut{}, errors.New(noChannels)
				}

				return nil, guideOut{}, fmt.Errorf("no channel %q: the channels are %s", want, strings.Join(names, ", "))
			}
			channelID = channels[at].ID
		}
		hours := in.Hours
		if hours <= 0 {
			hours = 24
		}
		offset := max(in.Offset, 0)
		now := time.Now()
		programmes, total, err := client.Guide(ctx, channelID, now, now.Add(time.Duration(hours)*time.Hour), offset, mcpregistry.LimitOr(in.Limit, 50))
		if err != nil {
			return nil, guideOut{}, err
		}

		out := guideOut{Programmes: make([]showing, 0, len(programmes)), Total: total, Offset: offset}
		for i := range programmes {
			out.Programmes = append(out.Programmes, showingOf(&programmes[i]))
		}
		if total == 0 {
			out.Note = "the guide holds nothing for those hours: no guide is set up, it has not been fetched (the task Refresh Guide), or " + noChannels
		}

		return nil, out, nil
	})

	type timersOut struct {
		Timers []timerRow `json:"timers" jsonschema:"each showing set to record, then each series timer"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "livetv_timers",
		Description: "What Live TV is set to record: a timer for each showing, soonest first as the server lists them, then the series timers, each of which records every showing of a series and makes a timer of its own for each. livetv_record sets one and livetv_timer_cancel takes one off.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, timersOut, error) {
		timers, err := client.Timers(ctx)
		if err != nil {
			return nil, timersOut{}, err
		}

		out := timersOut{Timers: make([]timerRow, 0, len(timers))}
		for i := range timers {
			out.Timers = append(out.Timers, timerRowOf(&timers[i]))
		}

		return nil, out, nil
	})

	type recordingsIn struct {
		Limit  int `json:"limit,omitempty"  jsonschema:"maximum rows, default 50"`
		Offset int `json:"offset,omitempty" jsonschema:"rows to skip, for the next page"`
	}
	type recordingRow struct {
		ID           string `json:"id"                      jsonschema:"a library item's id, which item_get reads"`
		Name         string `json:"name"`
		EpisodeTitle string `json:"episode_title,omitempty"`
		Channel      string `json:"channel,omitempty"`
		Start        string `json:"start,omitempty"`
		End          string `json:"end,omitempty"`
		Status       string `json:"status,omitempty"        jsonschema:"InProgress while it is still being recorded"`
		Path         string `json:"path,omitempty"`
	}
	type recordingsOut struct {
		Recordings []recordingRow `json:"recordings"`
		Total      int            `json:"total"`
		Offset     int            `json:"offset,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "livetv_recordings",
		Description: "The recordings Live TV has made and is making, with the file of each, a page at a time. A recording is a library item like any other.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in recordingsIn) (*mcp.CallToolResult, recordingsOut, error) {
		offset := max(in.Offset, 0)
		recordings, total, err := client.Recordings(ctx, offset, mcpregistry.LimitOr(in.Limit, 50))
		if err != nil {
			return nil, recordingsOut{}, err
		}

		out := recordingsOut{Recordings: make([]recordingRow, 0, len(recordings)), Total: total, Offset: offset}
		for _, rec := range recordings {
			out.Recordings = append(out.Recordings, recordingRow{ID: rec.ID, Name: rec.Name, EpisodeTitle: rec.EpisodeTitle, Channel: rec.ChannelName, Start: rec.Start, End: rec.End, Status: rec.Status, Path: rec.Path})
		}

		return nil, out, nil
	})

	type recordIn struct {
		ProgrammeID string `json:"programme_id"     jsonschema:"the showing to record: its id, as livetv_guide lists it"`
		Series      bool   `json:"series,omitempty" jsonschema:"record every showing of the showing's series from now on, with the server's own rules for which"`
	}
	type recordOut struct {
		Timer timerRow `json:"timer"          jsonschema:"the timer the server now lists"`
		Note  string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "livetv_record",
		Description: "Set Live TV to record a showing from the guide, by the showing's id, or with series every showing of its series from now on. The timer is the one the server itself would make for the showing, with its own defaults for how early it starts, how late it ends and, for a series, which showings count; the answer is the timer as the server then lists it. A showing or a series already set to record is refused. The recording is made when the showing airs, into the server's recordings folder, and takes a tuner while it does. A showing that is on now starts recording at once, and a series timer takes in the one on now; Jellyfin adds a library named Recordings when its first recording starts. On Emby this needs Emby Premiere and has only been tried against a server without it, which lists no showing to record; on Jellyfin it is tested end to end.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in recordIn) (*mcp.CallToolResult, recordOut, error) {
		id := strings.TrimSpace(in.ProgrammeID)
		if id == "" {
			return nil, recordOut{}, errors.New("give the showing's id, as livetv_guide lists it: nothing was changed")
		}
		// the timer this makes is told from the ones there by what was there before
		had, err := client.Timers(ctx)
		if err != nil {
			return nil, recordOut{}, err
		}
		if at := slices.IndexFunc(had, func(t embyfin.Timer) bool { return t.ProgramID == id && t.Series == in.Series }); at >= 0 {
			return nil, recordOut{}, fmt.Errorf("%s is already set to record: timer %s. Nothing was changed", had[at].Name, had[at].ID)
		}

		if err := client.Record(ctx, id, in.Series); err != nil {
			return nil, recordOut{}, fmt.Errorf("%w. Nothing was changed", err)
		}
		now, err := client.Timers(ctx)
		if err != nil {
			return nil, recordOut{}, fmt.Errorf("the server took the timer, and the timers could not be read after: %w", err)
		}
		at := slices.IndexFunc(now, func(t embyfin.Timer) bool {
			return t.Series == in.Series && t.ProgramID == id && !slices.ContainsFunc(had, func(h embyfin.Timer) bool { return h.ID == t.ID && h.Series == t.Series })
		})
		if at < 0 {
			return nil, recordOut{}, fmt.Errorf("the server answered yes, and lists no new timer for showing %s: livetv_timers lists what it has", id)
		}

		out := recordOut{Timer: timerRowOf(&now[at])}
		if in.Series {
			out.Note = "the series timer makes a timer of its own for each showing it will record: livetv_timers lists them"
		}

		return nil, out, nil
	})

	type cancelIn struct {
		ID string `json:"id" jsonschema:"the timer's id, as livetv_timers lists it: a showing's timer or a series timer"`
	}
	type cancelOut struct {
		Cancelled   timerRow `json:"cancelled"`
		AlsoRemoved int      `json:"also_removed,omitempty" jsonschema:"timers the series timer had made, which went with it"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "livetv_timer_cancel",
		Description: "Take a Live TV timer off, by its id: the showing is then not recorded, and with a series timer no showing of the series is, the timers it made going with it. A recording already made stays. livetv_record sets it again while the showing is still in the guide.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in cancelIn) (*mcp.CallToolResult, cancelOut, error) {
		id := strings.TrimSpace(in.ID)
		had, err := client.Timers(ctx)
		if err != nil {
			return nil, cancelOut{}, err
		}
		at := slices.IndexFunc(had, func(t embyfin.Timer) bool { return t.ID == id })
		if id == "" || at < 0 {
			return nil, cancelOut{}, fmt.Errorf("the server has no timer %q: livetv_timers lists the %d it has. Nothing was changed", id, len(had))
		}
		timer := had[at]

		if err := client.CancelTimer(ctx, timer.ID, timer.Series); err != nil {
			return nil, cancelOut{}, err
		}
		now, err := client.Timers(ctx)
		if err != nil {
			return nil, cancelOut{}, fmt.Errorf("the server took the cancel, and the timers could not be read after: %w", err)
		}
		if slices.ContainsFunc(now, func(t embyfin.Timer) bool { return t.ID == timer.ID && t.Series == timer.Series }) {
			return nil, cancelOut{}, fmt.Errorf("the server answered yes, and still lists timer %s (%s)", timer.ID, timer.Name)
		}

		return nil, cancelOut{Cancelled: timerRowOf(&timer), AlsoRemoved: max(len(had)-len(now)-1, 0)}, nil
	})
}
