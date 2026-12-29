package tools

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerNotifyTools adds the tool that sends Emby's administrators a notice.
func registerNotifyTools(r *registry) {
	client := r.client

	type in struct {
		Title string `json:"title"          jsonschema:"the notice's title, a few words"`
		Text  string `json:"text,omitempty" jsonschema:"a line or two under the title"`
		Link  string `json:"link,omitempty" jsonschema:"a web address the notice opens"`
	}
	type target struct {
		Account string `json:"account"`
		Service string `json:"service"        jsonschema:"the kind of target, as Emby names it: Webhooks, an email, a phone"`
		Name    string `json:"name,omitempty" jsonschema:"what the account called it"`
	}
	type out struct {
		Sent    bool     `json:"sent"           jsonschema:"the server took the notice"`
		Targets []target `json:"targets"        jsonschema:"where it goes: the notification targets an administrator has switched on and set to take notices from outside"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "server_notify",
		Description: "Send the server's administrators a notice, on Emby: a title, with a line of text and a link if given. Emby hands it to every notification target an administrator has set up under their own Notifications settings and set to take notices from outside (the event external.externalnotification) - a webhook, an email, a phone - and it leaves the server from there. targets lists them; with none the server still answers yes and nobody is told, which note says. A notice cannot be taken back. Jellyfin has no call for this.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		title := strings.TrimSpace(in.Title)
		if title == "" {
			return nil, out{}, errors.New("give the notice a title: nothing was sent")
		}
		// who would get it is read first: on a server that cannot say, nothing is sent
		targets, err := client.NoticeTargets(ctx)
		if err != nil {
			return nil, out{}, err
		}
		if err := client.NotifyAdmins(ctx, title, strings.TrimSpace(in.Text), strings.TrimSpace(in.Link)); err != nil {
			return nil, out{}, err
		}

		sent := out{Sent: true, Targets: make([]target, 0, len(targets))}
		for _, t := range targets {
			sent.Targets = append(sent.Targets, target{Account: t.Account, Service: t.Service, Name: t.Name})
		}
		if len(targets) == 0 {
			sent.Note = "the server took the notice, and no administrator has a notification target set to take notices from outside, so nobody was told: one is added in Emby under the account's Notifications"
		}

		return nil, sent, nil
	})
}
