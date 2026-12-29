package embyfin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	apiclient "github.com/katbyte/pandorest/client"
)

// Programme is one showing in the guide: what is on a channel from Start to End.
type Programme struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	EpisodeTitle string `json:"EpisodeTitle"`
	Overview     string `json:"Overview"`
	ChannelID    string `json:"ChannelId"`
	ChannelName  string `json:"ChannelName"`
	Start        string `json:"StartDate"`
	End          string `json:"EndDate"`
	Season       *int   `json:"ParentIndexNumber"`
	Episode      *int   `json:"IndexNumber"`
	IsSeries     bool   `json:"IsSeries"`
	// TimerID is the recording scheduled for this showing, and SeriesTimerID the one for every showing of its series, when there is one
	TimerID       string `json:"TimerId"`
	SeriesTimerID string `json:"SeriesTimerId"`
}

// Channel is one Live TV channel, with what it is showing now when the guide knows.
type Channel struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
	// Jellyfin gives the number under both names and Emby under one of them
	Number        string     `json:"Number"`
	ChannelNumber string     `json:"ChannelNumber"`
	Now           *Programme `json:"CurrentProgram"`
}

// Timer is a recording the server is set to make: of one showing, or - a series timer - of every showing of a series.
type Timer struct {
	ID          string `json:"Id"`
	Name        string `json:"Name"`
	ChannelName string `json:"ChannelName"`
	Start       string `json:"StartDate"`
	End         string `json:"EndDate"`
	Status      string `json:"Status"`
	ProgramID   string `json:"ProgramId"`
	// SeriesTimerID is the series timer that made this one, when one did
	SeriesTimerID string `json:"SeriesTimerId"`
	// Series marks a series timer, which the server keeps apart from the rest
	Series bool `json:"-"`
}

// Recording is one recording the server has made or is making.
type Recording struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	EpisodeTitle string `json:"EpisodeTitle"`
	ChannelName  string `json:"ChannelName"`
	Start        string `json:"StartDate"`
	End          string `json:"EndDate"`
	Status       string `json:"Status"`
	Path         string `json:"Path"`
}

type page[T any] struct {
	Items            []T
	TotalRecordCount int
}

// liveTV reads one of Live TV's lists as the server's own JSON, as an account that sees everything.
func liveTV[T any](ctx context.Context, c *Client, path string, q url.Values, what string) (rows []T, total int, err error) {
	if q == nil {
		q = url.Values{}
	}
	viewer, err := c.FullViewerID(ctx, false)
	if err != nil {
		return nil, 0, err
	}
	q.Set("UserId", viewer)

	var out page[T]
	if err := c.document(ctx, path+"?"+q.Encode(), what, &out); err != nil {
		return nil, 0, err
	}

	return out.Items, out.TotalRecordCount, nil
}

// Channels lists the Live TV channels with what each is showing now. A server with no tuner lists none, and so does an Emby without Emby Premiere,
// which Live TV needs there (seen on 4.10).
func (c *Client) Channels(ctx context.Context) ([]Channel, error) {
	channels, _, err := liveTV[Channel](ctx, c, "/LiveTv/Channels", url.Values{"AddCurrentProgram": {"true"}}, "the Live TV channels")
	for i := range channels {
		if channels[i].Number == "" {
			channels[i].Number = channels[i].ChannelNumber
		}
	}

	return channels, err
}

// Guide lists what the guide holds from one time to another, soonest first, on one channel or on all, a page at a time, and how many showings there
// are in all.
func (c *Client) Guide(ctx context.Context, channelID string, from, to time.Time, start, limit int) ([]Programme, int, error) {
	q := url.Values{"MinEndDate": {from.UTC().Format(time.RFC3339)}, "MaxStartDate": {to.UTC().Format(time.RFC3339)}, "SortBy": {"StartDate"}, "Fields": {"Overview,ChannelInfo"}}
	if channelID != "" {
		q.Set("ChannelIds", channelID)
	}
	if start > 0 {
		q.Set("StartIndex", strconv.Itoa(start))
	}
	if limit > 0 {
		q.Set("Limit", strconv.Itoa(limit))
	}

	return liveTV[Programme](ctx, c, "/LiveTv/Programs", q, "the Live TV guide")
}

// Timers lists the recordings the server is set to make: each showing's, then each series'.
func (c *Client) Timers(ctx context.Context) ([]Timer, error) {
	timers, _, err := liveTV[Timer](ctx, c, "/LiveTv/Timers", nil, "the Live TV timers")
	if err != nil {
		return nil, err
	}
	series, _, err := liveTV[Timer](ctx, c, "/LiveTv/SeriesTimers", nil, "the Live TV series timers")
	if err != nil {
		return nil, err
	}
	for i := range series {
		series[i].Series = true
	}

	return append(timers, series...), nil
}

// Recordings lists the recordings the server has made, a page at a time, and how many there are in all.
func (c *Client) Recordings(ctx context.Context, start, limit int) ([]Recording, int, error) {
	q := url.Values{"Fields": {"Path,ChannelInfo"}}
	if start > 0 {
		q.Set("StartIndex", strconv.Itoa(start))
	}
	if limit > 0 {
		q.Set("Limit", strconv.Itoa(limit))
	}

	return liveTV[Recording](ctx, c, "/LiveTv/Recordings", q, "the Live TV recordings")
}

// Record sets the server to record a showing, by the showing's id, or with series every showing of its series: the server is asked for the timer it
// would make for the showing, with its own defaults, and that is sent back as it came, since both servers want the whole of it.
func (c *Client) Record(ctx context.Context, programmeID string, series bool) error {
	if programmeID == "" {
		return errors.New("a showing's id is needed to record it")
	}
	var timer map[string]any
	if err := c.document(ctx, "/LiveTv/Timers/Defaults?ProgramId="+url.QueryEscape(programmeID), "the timer the server would make", &timer); err != nil {
		return fmt.Errorf("the server has no timer to offer for showing %s: %w", programmeID, err)
	}
	path := "/LiveTv/Timers"
	if series {
		path = "/LiveTv/SeriesTimers"
	}

	return c.liveTVWrite(ctx, http.MethodPost, path, timer)
}

// CancelTimer takes a timer off the server, a series timer with series: nothing more is recorded for it. Both servers refuse an id they do not know.
func (c *Client) CancelTimer(ctx context.Context, id string, series bool) error {
	path := "/LiveTv/Timers/"
	if series {
		path = "/LiveTv/SeriesTimers/"
	}

	return c.liveTVWrite(ctx, http.MethodDelete, path+url.PathEscape(id), nil)
}

// liveTVWrite sends one Live TV change, a timer's whole document when there is one.
func (c *Client) liveTVWrite(ctx context.Context, method, path string, body any) error {
	opts := apiclient.RequestOptions{ExpectedStatusCodes: []int{http.StatusNoContent, http.StatusOK}, HTTPMethod: method, Path: path}
	if body != nil {
		opts.ContentType = "application/json"
	}
	req, err := c.base().NewRequest(ctx, opts)
	if err != nil {
		return err
	}
	if body != nil {
		if err := req.Marshal(body); err != nil {
			return err
		}
	}
	_, err = req.Execute(ctx)

	return err
}
