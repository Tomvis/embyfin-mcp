package embyfin

import (
	"context"
	"errors"
	"slices"

	"github.com/katbyte/embyfin-mcp/sdk/emby/4.10.0.40/emby"
)

// ErrNoticeOnEmby is what NotifyAdmins answers on Jellyfin, which has no call for it.
var ErrNoticeOnEmby = errors.New("a notice to the administrators is sent on Emby alone: Jellyfin has no call for it")

// noticeEvent is the event Emby hands a notice from outside to its notification targets as.
const noticeEvent = "external.externalnotification"

// NoticeTarget is one place an administrator has set a notice to go: a webhook, an email, a phone.
type NoticeTarget struct {
	Account string
	// Service is the kind of target, as Emby names it (Webhooks), and Name what the account called it
	Service, Name string
}

// NotifyAdmins sends the administrators a notice, on Emby: a title, a line of text and a link, each but the title optional. Emby hands it to every
// notification target an administrator has set to take notices from outside, and answers yes whether or not there is one (seen on 4.10):
// NoticeTargets says who would get it.
func (c *Client) NotifyAdmins(ctx context.Context, title, text, link string) error {
	if !c.isEmby() {
		return ErrNoticeOnEmby
	}
	_, err := c.emby.Notifications.PostNotificationsAdmin(ctx, emby.ApiAddAdminNotification{}, emby.PostNotificationsAdminOptions{Name: title, Description: text, Url: link})

	return err
}

// NoticeTargets lists the notification targets a notice from NotifyAdmins goes to: the ones an administrator has switched on and set to take notices
// from outside.
func (c *Client) NoticeTargets(ctx context.Context) ([]NoticeTarget, error) {
	if !c.isEmby() {
		return nil, ErrNoticeOnEmby
	}
	users, err := c.Users(ctx)
	if err != nil {
		return nil, err
	}

	targets := []NoticeTarget{}
	for i := range users {
		if !users[i].Policy.IsAdministrator || users[i].Policy.IsDisabled {
			continue
		}
		var kept struct {
			Notifications []struct {
				ServiceName, FriendlyName string
				Enabled                   bool
				EventIDs                  []string `json:"EventIds"`
			}
		}
		if err := c.document(ctx, "/Users/"+users[i].ID+"/TypedSettings/usernotifications", "the account's notification targets", &kept); err != nil {
			return nil, err
		}
		for _, n := range kept.Notifications {
			if n.Enabled && slices.Contains(n.EventIDs, noticeEvent) {
				targets = append(targets, NoticeTarget{Account: users[i].Name, Service: n.ServiceName, Name: n.FriendlyName})
			}
		}
	}

	return targets, nil
}
