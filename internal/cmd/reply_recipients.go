package cmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/chatwoot/cli/internal/output"
	"github.com/chatwoot/cli/internal/sdk"
)

const emailChannelType = "Channel::Email"

// emailsFlag is a comma-separated list of emails. The flag can be repeated.
type emailsFlag []string

// Decode rejects a list with no emails. Without this, `--to "$UNSET"` would
// look like no flag and the reply would go to everyone on the thread.
func (f *emailsFlag) Decode(ctx *kong.DecodeContext) error {
	var value string
	if err := ctx.Scan.PopValueInto("emails", &value); err != nil {
		return err
	}
	found := false
	for email := range strings.SplitSeq(value, ",") {
		if email = strings.TrimSpace(email); email != "" {
			*f = append(*f, email)
			found = true
		}
	}
	if !found {
		return errors.New("needs at least one email")
	}
	return nil
}

func (c *ConvReplyCmd) hasRecipientFlags() bool {
	return len(c.To)+len(c.CC)+len(c.BCC) > 0
}

func (c *ConvReplyCmd) checkRecipientFlags() error {
	if !c.hasRecipientFlags() {
		return nil
	}
	if c.Private {
		return errors.New("a private note is not emailed, so --to, --cc and --bcc can't be used with --private")
	}
	if len(c.To) == 0 {
		return errors.New("--to is required with --cc or --bcc, because the flags replace everyone on the thread")
	}
	return nil
}

// recipients returns who the reply is emailed to, or nil if the message is a
// private note or the inbox is not an email inbox.
func (c *ConvReplyCmd) recipients(app *App) (*sdk.Recipients, error) {
	if c.Private {
		return nil, nil
	}
	conv, err := app.Client.Conversations().Get(c.ID)
	if err != nil {
		return nil, err
	}
	if conv.Meta.Channel != emailChannelType {
		if c.hasRecipientFlags() {
			return nil, fmt.Errorf("--to, --cc and --bcc only work on email inboxes, and conversation %d is not in one", c.ID)
		}
		return nil, nil
	}
	if c.hasRecipientFlags() {
		return &sdk.Recipients{To: c.To, CC: c.CC, BCC: c.BCC}, nil
	}

	recipients, err := threadRecipients(app, conv)
	if err != nil {
		return nil, fmt.Errorf("could not work out who to email, so nothing was sent (use --to to choose): %w", err)
	}
	return recipients, nil
}

// threadRecipients returns everyone on the email thread. It uses the
// conversation's contact if the thread doesn't say who to reply to.
func threadRecipients(app *App, conv *sdk.Conversation) (*sdk.Recipients, error) {
	inbox, err := app.Client.Inboxes().Get(conv.InboxID)
	if err != nil {
		return nil, err
	}
	lastEmail, err := app.Client.Messages(conv.ID).LastEmail()
	if err != nil {
		return nil, err
	}
	contactEmail := ""
	if conv.Meta.Sender != nil {
		contactEmail = conv.Meta.Sender.Email
	}

	recipients := sdk.ReplyRecipients(lastEmail, contactEmail, inbox.Email, inbox.ForwardToEmail)
	if len(recipients.To) == 0 {
		if contactEmail == "" {
			return nil, errors.New("the thread has no recipients and the contact has no email")
		}
		recipients.To = []string{contactEmail}
		recipients.CC = slices.DeleteFunc(recipients.CC, func(email string) bool { return email == contactEmail })
	}
	return &recipients, nil
}

func printRecipients(r *sdk.Recipients) {
	if r == nil {
		return
	}
	for _, field := range []struct {
		label  string
		emails []string
	}{{"To:", r.To}, {"CC:", r.CC}, {"BCC:", r.BCC}} {
		if len(field.emails) > 0 {
			fmt.Printf("  %-4s %s\n", field.label, output.SanitizeText(strings.Join(field.emails, ", ")))
		}
	}
}
