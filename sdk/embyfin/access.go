package embyfin

import (
	"context"
	"errors"
	"slices"
	"strconv"
)

// Key is one API key the server has handed out. Token is the key itself, which opens the whole server to whoever holds it: it names the key to
// RevokeKey and is never to be shown.
type Key struct {
	Token   string `json:"-"`
	App     string
	Created string
	// LastUsed is when the key last read the server, which Emby alone keeps
	LastUsed string
	// DeviceID is the device Emby files the key under: one device for every key it makes (seen on 4.10). Empty on Jellyfin, whose keys are no device
	DeviceID string
	// Own marks the key this client reads the server with
	Own bool
}

// Keys lists the API keys the server has handed out.
func (c *Client) Keys(ctx context.Context) ([]Key, error) {
	if c.isEmby() {
		res, err := c.emby.Sessions.GetAuthKeys(ctx)
		if err != nil {
			return nil, err
		}
		listed := orEmpty(res.Answer).Items
		keys := make([]Key, 0, len(listed))
		for i := range listed {
			k := &listed[i]
			keys = append(keys, Key{Token: k.AccessToken, App: k.AppName, Created: embyDate(k.DateCreated), LastUsed: embyDate(k.DateLastActivity), DeviceID: strconv.Itoa(k.DeviceId), Own: k.AccessToken == c.token})
		}

		return keys, nil
	}

	res, err := c.jf.Authentication.GetKeys(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]Key, 0, len(res.Answer.Items))
	for i := range res.Answer.Items {
		k := &res.Answer.Items[i]
		keys = append(keys, Key{Token: k.AccessToken, App: k.AppName, Created: jfDate(k.DateCreated), Own: k.AccessToken == c.token})
	}

	return keys, nil
}

// CreateKey makes an API key under a name and answers with it, the key itself in Token. Neither server answers with the key it made, so it is told
// from the ones there before; both make a second key under a name already used (seen on Emby 4.10 and Jellyfin 12.4).
func (c *Client) CreateKey(ctx context.Context, app string) (*Key, error) {
	had, err := c.Keys(ctx)
	if err != nil {
		return nil, err
	}

	if c.isEmby() {
		_, err = c.emby.Sessions.PostAuthKeys(ctx, app)
	} else {
		_, err = c.jf.Authentication.CreateKey(ctx, app)
	}
	if err != nil {
		return nil, err
	}

	now, err := c.Keys(ctx)
	if err != nil {
		return nil, err
	}
	for i := range now {
		if now[i].App == app && !slices.ContainsFunc(had, func(k Key) bool { return k.Token == now[i].Token }) {
			return &now[i], nil
		}
	}

	return nil, errors.New("the server answered yes, and lists no new key")
}

// RevokeKey ends an API key, by the key itself: whatever reads the server with it is refused from then on. Both servers answer yes for a key they
// never made (seen on Emby 4.10 and Jellyfin 12.4), so a caller that has to know reads Keys after.
func (c *Client) RevokeKey(ctx context.Context, token string) error {
	if c.isEmby() {
		_, err := c.emby.Sessions.PostAuthKeysByKeyDelete(ctx, token)

		return err
	}
	_, err := c.jf.Authentication.RevokeKey(ctx, token)

	return err
}

// ForgetDevice takes a device off the server's list, by its id, and signs out whatever was signed in from it: its token is refused from then on, and
// the account's other devices stay signed in. The device is listed again the next time someone signs in from it. Emby answers yes for a device it
// does not know and Jellyfin refuses one (seen on 4.10 and 12.4).
func (c *Client) ForgetDevice(ctx context.Context, id string) error {
	if c.isEmby() {
		_, err := c.emby.Device.DeleteDevices(ctx, id)

		return err
	}
	_, err := c.jf.Device.DeleteDevice(ctx, id)

	return err
}
