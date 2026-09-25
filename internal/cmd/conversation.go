package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/chatwoot/cli/internal/lock"
	"github.com/chatwoot/cli/internal/output"
	"github.com/chatwoot/cli/internal/sdk"
)

// -----------------------------------------------------------------------------
// Plural: `chatwoot convs` — list conversations.
// -----------------------------------------------------------------------------

type ConvsCmd struct {
	Status   string   `short:"s" default:"open" help:"Only conversations with this status: open, resolved, pending, or snoozed."`
	Inbox    int      `short:"i" help:"Only this inbox (IDs are in 'chatwoot inboxes')."`
	Assignee string   `default:"me" help:"Whose conversations: me, unassigned, or all."`
	Team     int      `help:"Only this team (IDs are in 'chatwoot teams')."`
	Label    []string `short:"l" help:"Only conversations with these labels, like billing,urgent."`
	Query    string   `help:"Search for words in the messages."`
	Page     int      `short:"p" default:"1" help:"Which page of results to show."`
}

func (c *ConvsCmd) Help() string {
	return `With no flags, this shows the open conversations assigned to you.

Examples:
  chatwoot convs                          Your open conversations
  chatwoot convs --assignee all           Everyone's open conversations
  chatwoot convs --assignee unassigned    Nobody has picked these up yet
  chatwoot convs -s resolved -l billing   Resolved, labeled billing
  chatwoot convs --query "refund"         Search the messages
  chatwoot convs -q                       Just the IDs, for scripts`
}

func (c *ConvsCmd) Run(app *App) error {
	resp, err := app.Client.Conversations().List(sdk.ListOptions{
		Status:       c.Status,
		InboxID:      c.Inbox,
		AssigneeType: c.Assignee,
		TeamID:       c.Team,
		Query:        c.Query,
		Labels:       c.Label,
		Page:         c.Page,
	})
	if err != nil {
		return err
	}

	if app.Printer.Format == "json" && !app.Printer.Quiet {
		app.Printer.PrintJSON(resp)
		return nil
	}

	convos := resp.Data.Payload
	if len(convos) == 0 {
		fmt.Println("No conversations found.")
		return nil
	}

	headers := []string{"ID", "Status", "Contact", "Assignee", "Inbox", "Labels", "Last Activity"}
	rows := make([][]string, 0, len(convos))
	for _, conv := range convos {
		rows = append(rows, []string{
			strconv.Itoa(conv.ID),
			conv.Status,
			senderName(conv),
			assigneeName(conv),
			conv.Meta.Channel,
			labelsString(conv.Labels),
			formatTimestamp(conv.LastActivityAt),
		})
	}

	app.Printer.PrintTable(headers, rows)
	return nil
}

// -----------------------------------------------------------------------------
// Singular: `chatwoot conv <verb> <id> ...` — context for one conversation.
// -----------------------------------------------------------------------------

type ConvCmd struct {
	View     ConvViewCmd     `cmd:"" default:"withargs" help:"Show the conversation. You can leave out 'view': 'chatwoot conv 123' works too."`
	Messages ConvMessagesCmd `cmd:"" help:"Show the messages in the conversation."`
	Reply    ConvReplyCmd    `cmd:"" help:"Send a reply the customer will see, or a private note with --private."`
	Resolve  ConvResolveCmd  `cmd:"" help:"Mark the conversation as resolved."`
	Open     ConvOpenCmd     `cmd:"" help:"Reopen the conversation."`
	Pending  ConvPendingCmd  `cmd:"" help:"Mark the conversation as pending."`
	Snooze   ConvSnoozeCmd   `cmd:"" help:"Snooze the conversation until the customer replies, or until a time you pick."`
	Assign   ConvAssignCmd   `cmd:"" help:"Assign the conversation to an agent, a team, or both."`
	Unassign ConvUnassignCmd `cmd:"" help:"Remove the assigned agent."`
	Label    ConvLabelCmd    `cmd:"" help:"Set the conversation's labels. This replaces the labels it has now."`
	Priority ConvPriorityCmd `cmd:"" help:"Set the priority, or clear it with none."`
	Contact  ConvContactCmd  `cmd:"" help:"Show the contact who started the conversation."`
}

func (c *ConvCmd) Help() string {
	return `Put the conversation ID first, then what to do.

Examples:
  chatwoot conv 123                             Show conversation 123
  chatwoot conv 123 messages                    Read its messages
  chatwoot conv 123 reply "On it!"              Reply to the customer
  chatwoot conv 123 reply "Called" --private    Leave a note for your team
  chatwoot conv 123 resolve                     Mark it resolved
  chatwoot conv 123 assign --agent me           Take it yourself

A link copied from the dashboard works in place of "conv 123".`
}

// -- view ---------------------------------------------------------------------

type ConvViewCmd struct {
	ID int `arg:"" help:"The conversation ID."`
}

func (c *ConvViewCmd) Run(app *App) error {
	conv, err := app.Client.Conversations().Get(c.ID)
	if err != nil {
		return err
	}

	if app.Printer.Format == "json" && !app.Printer.Quiet {
		app.Printer.PrintJSON(conv)
		return nil
	}

	sender := ""
	if conv.Meta.Sender != nil {
		sender = conv.Meta.Sender.Name
		if conv.Meta.Sender.Email != "" {
			sender += " <" + conv.Meta.Sender.Email + ">"
		}
	}
	team := ""
	if conv.Meta.Team != nil {
		team = conv.Meta.Team.Name
	}
	priority := "none"
	if conv.Priority != nil {
		priority = *conv.Priority
	}

	app.Printer.PrintDetail([]output.KeyValue{
		{Key: "ID", Value: strconv.Itoa(conv.ID)},
		{Key: "Status", Value: conv.Status},
		{Key: "Priority", Value: priority},
		{Key: "Contact", Value: sender},
		{Key: "Assignee", Value: assigneeName(*conv)},
		{Key: "Team", Value: team},
		{Key: "Channel", Value: conv.Meta.Channel},
		{Key: "Labels", Value: labelsString(conv.Labels)},
		{Key: "Messages", Value: strconv.Itoa(conv.MessagesCount)},
		{Key: "Created", Value: formatTimestamp(conv.CreatedAt)},
		{Key: "Last Activity", Value: formatTimestamp(conv.LastActivityAt)},
	})
	return nil
}

// -- messages -----------------------------------------------------------------

type ConvMessagesCmd struct {
	ID     int `arg:"" help:"The conversation ID."`
	Before int `help:"Show messages older than this message ID."`
	After  int `help:"Show messages newer than this message ID."`
}

func (c *ConvMessagesCmd) Run(app *App) error {
	resp, err := app.Client.Messages(c.ID).List(c.Before, c.After)
	if err != nil {
		return err
	}

	if app.Printer.Format == "json" && !app.Printer.Quiet {
		app.Printer.PrintJSON(resp)
		return nil
	}

	if len(resp.Payload) == 0 {
		fmt.Println("No messages found.")
		return nil
	}

	headers := []string{"ID", "Type", "Sender", "Content", "Time"}
	rows := make([][]string, 0, len(resp.Payload))
	for _, msg := range resp.Payload {
		sender := ""
		if msg.Sender != nil {
			sender = msg.Sender.Name
		}
		msgType := messageTypeName(msg.MessageType)
		if msg.Private {
			msgType = "note"
		}
		rows = append(rows, []string{
			strconv.Itoa(msg.ID),
			msgType,
			sender,
			truncate(strings.ReplaceAll(msg.Content, "\n", " "), 60),
			formatTimestamp(msg.CreatedAt),
		})
	}

	app.Printer.PrintTable(headers, rows)
	return nil
}

// -- per-conversation lock ----------------------------------------------------

// withConvLock runs fn while holding the per-conversation lock, so concurrent
// chatwoot processes can't mutate the same conversation at once. If another
// process holds the lock, it fails fast instead of waiting: a queued duplicate
// would still fire after the holder finishes, which is exactly what the lock
// exists to prevent.
func withConvLock(app *App, id int, fn func() error) error {
	lk, err := lock.AcquireConversation(convLockScope(app), id)
	if err != nil {
		if errors.Is(err, lock.ErrLocked) {
			return fmt.Errorf("conversation %d: another chatwoot command is already running on this conversation; try again in a moment", id)
		}
		return err
	}
	defer lk.Release()
	return fn()
}

// printWriteResult reports a finished write: the id in quiet mode, result with
// -o json, and text otherwise.
func printWriteResult(app *App, id int, result any, text string) {
	switch {
	case app.Printer.Quiet:
		_, _ = fmt.Fprintln(app.Printer.Writer, id)
	case app.Printer.Format == "json":
		app.Printer.PrintJSON(result)
	default:
		_, _ = fmt.Fprintln(app.Printer.Writer, text)
	}
}

// convLockScope names the account a conversation lock belongs to, since the
// same conversation ID on two accounts is two different conversations.
func convLockScope(app *App) string {
	if app == nil || app.Account == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s#%d", strings.TrimRight(app.Account.BaseURL, "/"), app.Account.ID)))
	return hex.EncodeToString(sum[:6])
}
// -- reply --------------------------------------------------------------------

type ConvReplyCmd struct {
	ID      int    `arg:"" help:"The conversation ID."`
	Text    string `arg:"" help:"What to send. Put it in quotes."`
	Private bool   `help:"Post a private note only your team can see, instead of a reply."`

	To     emailsFlag `placeholder:"EMAIL,..." help:"Email only these people, instead of everyone on the thread. Works in email inboxes."`
	CC     emailsFlag `placeholder:"EMAIL,..." help:"People to copy on the email. Needs --to."`
	BCC    emailsFlag `placeholder:"EMAIL,..." help:"People to copy without the others seeing. Needs --to."`
	DryRun bool       `help:"Show who would get the email, without sending anything."`
}

func (c *ConvReplyCmd) Help() string {
	return `Without --private, the customer sees your reply right away, and it can't be
taken back.

In an email inbox, your reply goes to everyone on the thread. Use --dry-run to
see who that is. To choose the people yourself, list them all with --to, --cc,
and --bcc.

Examples:
  chatwoot conv 123 reply "Thanks, we're on it!"
  chatwoot conv 123 reply "Refund approved by finance" --private
  chatwoot conv 123 reply "All fixed!" --dry-run
  chatwoot conv 123 reply "All fixed!" --to jane@example.com`
}

func (c *ConvReplyCmd) Run(app *App) error {
	if err := c.checkRecipientFlags(); err != nil {
		return err
	}
	return withConvLock(app, c.ID, func() error {
		recipients, err := c.recipients(app)
		if err != nil {
			return err
		}
		kind := "reply"
		if c.Private {
			kind = "note"
		}

		if c.DryRun {
			// Quiet mode prints the message ID, and a dry run has none.
			if !app.Printer.Quiet {
				text := fmt.Sprintf("Would send %s on conversation %d.", kind, c.ID)
				printWriteResult(app, c.ID, c.dryRunResult(recipients), text+recipientLines(recipients)+"\nDry run, nothing was sent.")
			}
			return nil
		}

		body := sdk.CreateMessageRequest{Content: c.Text, MessageType: "outgoing", Private: c.Private}
		if recipients != nil {
			body.ToEmails = strings.Join(recipients.To, ",")
			body.CCEmails = strings.Join(recipients.CC, ",")
			body.BCCEmails = strings.Join(recipients.BCC, ",")
		}
		msg, err := app.Client.Messages(c.ID).Create(body)
		if err != nil {
			return err
		}
		text := fmt.Sprintf("Sent %s on conversation %d (message %d).", kind, c.ID, msg.ID)
		printWriteResult(app, msg.ID, msg, text+recipientLines(recipients))
		return nil
	})
}

// -- status verbs: resolve / open / pending / snooze --------------------------

type ConvResolveCmd struct {
	ID int `arg:"" help:"The conversation ID."`
}

func (c *ConvResolveCmd) Run(app *App) error {
	return withConvLock(app, c.ID, func() error {
		return setStatus(app, c.ID, "resolved", nil)
	})
}

type ConvOpenCmd struct {
	ID int `arg:"" help:"The conversation ID."`
}

func (c *ConvOpenCmd) Run(app *App) error {
	return withConvLock(app, c.ID, func() error {
		return setStatus(app, c.ID, "open", nil)
	})
}

type ConvPendingCmd struct {
	ID int `arg:"" help:"The conversation ID."`
}

func (c *ConvPendingCmd) Run(app *App) error {
	return withConvLock(app, c.ID, func() error {
		return setStatus(app, c.ID, "pending", nil)
	})
}

type ConvSnoozeCmd struct {
	ID    int    `arg:"" help:"The conversation ID."`
	Until string `help:"When it should come back: a length of time like 4h, 2d, or 1w, or a date like 2026-05-10. Leave out to wait for the customer's next reply."`
}

func (c *ConvSnoozeCmd) Help() string {
	return `A snoozed conversation leaves your open list and comes back on its own.

Examples:
  chatwoot conv 123 snooze                  Until the customer replies
  chatwoot conv 123 snooze --until 4h       For four hours
  chatwoot conv 123 snooze --until 7d       For a week
  chatwoot conv 123 snooze --until 2026-05-10`
}

func (c *ConvSnoozeCmd) Run(app *App) error {
	var until *int64
	if c.Until != "" {
		ts, err := parseSnoozeUntil(c.Until)
		if err != nil {
			return err
		}
		until = &ts
	}
	return withConvLock(app, c.ID, func() error {
		return setStatus(app, c.ID, "snoozed", until)
	})
}

func setStatus(app *App, id int, status string, snoozedUntil *int64) error {
	if _, err := app.Client.Conversations().ToggleStatus(id, status, snoozedUntil); err != nil {
		return err
	}
	result := map[string]any{"id": id, "status": status, "snoozed_until": snoozedUntil}
	text := fmt.Sprintf("Conversation %d -> %s.", id, status)
	if snoozedUntil != nil {
		text = fmt.Sprintf("Conversation %d -> %s (until %s).", id, status, formatTimestamp(*snoozedUntil))
	}
	printWriteResult(app, id, result, text)
	return nil
}

func parseSnoozeUntil(s string) (int64, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return time.Now().Add(d).Unix(), nil
	}
	if d, ok := parseExtendedDuration(s); ok {
		return time.Now().Add(d).Unix(), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix(), nil
		}
	}
	return 0, fmt.Errorf("invalid --until %q (try 24h, 7d, or 2026-05-10)", s)
}

func parseExtendedDuration(s string) (time.Duration, bool) {
	if len(s) < 2 {
		return 0, false
	}
	unit := s[len(s)-1]
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil {
		return 0, false
	}
	switch unit {
	case 'd':
		return time.Duration(n) * 24 * time.Hour, true
	case 'w':
		return time.Duration(n) * 7 * 24 * time.Hour, true
	}
	return 0, false
}

// -- assign / unassign --------------------------------------------------------

type ConvAssignCmd struct {
	ID    int    `arg:"" help:"The conversation ID."`
	Agent string `help:"Who to assign: me, an agent ID, part of their name, or the start of their email."`
	Team  int    `help:"Team to assign (IDs are in 'chatwoot teams')."`
}

func (c *ConvAssignCmd) Help() string {
	return `If a name matches more than one agent, nothing changes and you'll see who
matched, so you can use their ID instead.

Examples:
  chatwoot conv 123 assign --agent me
  chatwoot conv 123 assign --agent alice
  chatwoot conv 123 assign --agent 42 --team 7
  chatwoot conv 123 assign --team 7`
}

func (c *ConvAssignCmd) Run(app *App) error {
	if c.Agent == "" && c.Team == 0 {
		return fmt.Errorf("--agent or --team required")
	}
	// Lock before resolveAgent: its agents/profile lookup is an API call, and
	// a lock conflict must surface before any request, not as a masked lookup
	// error or a delayed failure.
	var agentPtr *int
	if err := withConvLock(app, c.ID, func() error {
		if c.Agent != "" {
			id, err := resolveAgent(app, c.Agent)
			if err != nil {
				return err
			}
			agentPtr = &id
		}
		_, err := app.Client.Conversations().Assign(c.ID, agentPtr, c.Team)
		return err
	}); err != nil {
		return err
	}
	result := map[string]any{"id": c.ID}
	if agentPtr != nil {
		result["assignee_id"] = *agentPtr
	}
	if c.Team > 0 {
		result["team_id"] = c.Team
	}
	var text string
	switch {
	case agentPtr != nil && c.Team > 0:
		text = fmt.Sprintf("Conversation %d assigned to agent %d, team %d.", c.ID, *agentPtr, c.Team)
	case agentPtr != nil:
		text = fmt.Sprintf("Conversation %d assigned to agent %d.", c.ID, *agentPtr)
	default:
		text = fmt.Sprintf("Conversation %d assigned to team %d.", c.ID, c.Team)
	}
	printWriteResult(app, c.ID, result, text)
	return nil
}

type ConvUnassignCmd struct {
	ID int `arg:"" help:"The conversation ID."`
}

func (c *ConvUnassignCmd) Run(app *App) error {
	if err := withConvLock(app, c.ID, func() error {
		return app.Client.Conversations().Unassign(c.ID)
	}); err != nil {
		return err
	}
	result := map[string]any{"id": c.ID, "assignee_id": nil}
	printWriteResult(app, c.ID, result, fmt.Sprintf("Conversation %d unassigned.", c.ID))
	return nil
}

// -- label --------------------------------------------------------------------

type ConvLabelCmd struct {
	ID     int      `arg:"" help:"The conversation ID."`
	Labels []string `arg:"" help:"The labels it should have, like billing,urgent."`
}

func (c *ConvLabelCmd) Help() string {
	return `Any label you leave out is removed. To add one, include the labels it
already has (see 'chatwoot conv 123').

Examples:
  chatwoot conv 123 label billing,urgent
  chatwoot conv 123 label billing urgent`
}

func (c *ConvLabelCmd) Run(app *App) error {
	flat := make([]string, 0, len(c.Labels))
	for _, raw := range c.Labels {
		for _, part := range strings.Split(raw, ",") {
			if t := strings.TrimSpace(part); t != "" {
				flat = append(flat, t)
			}
		}
	}
	var saved []string
	if err := withConvLock(app, c.ID, func() error {
		var err error
		saved, err = app.Client.Labels(c.ID).Add(flat)
		return err
	}); err != nil {
		return err
	}
	result := map[string]any{"id": c.ID, "labels": saved}
	printWriteResult(app, c.ID, result, fmt.Sprintf("Conversation %d labels: %s", c.ID, strings.Join(flat, ", ")))
	return nil
}

// -- priority -----------------------------------------------------------------

type ConvPriorityCmd struct {
	ID    int    `arg:"" help:"The conversation ID."`
	Level string `arg:"" enum:"urgent,high,medium,low,none" help:"One of urgent, high, medium, or low. Use none to clear it."`
}

func (c *ConvPriorityCmd) Run(app *App) error {
	value := c.Level
	if value == "none" {
		value = ""
	}
	if err := withConvLock(app, c.ID, func() error {
		return app.Client.Conversations().UpdatePriority(c.ID, value)
	}); err != nil {
		return err
	}
	result := map[string]any{"id": c.ID, "priority": nil}
	if value != "" {
		result["priority"] = value
	}
	printWriteResult(app, c.ID, result, fmt.Sprintf("Conversation %d priority -> %s.", c.ID, c.Level))
	return nil
}

// -- contact ------------------------------------------------------------------

type ConvContactCmd struct {
	ID int `arg:"" help:"The conversation ID."`
}

func (c *ConvContactCmd) Run(app *App) error {
	conv, err := app.Client.Conversations().Get(c.ID)
	if err != nil {
		return err
	}
	if conv.Meta.Sender == nil {
		return fmt.Errorf("conversation %d has no associated contact", c.ID)
	}
	contact, err := app.Client.Contacts().Get(conv.Meta.Sender.ID)
	if err != nil {
		return err
	}
	return renderContact(app, contact)
}

// -----------------------------------------------------------------------------
// Helpers.
// -----------------------------------------------------------------------------

func resolveAgent(app *App, ref string) (int, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return 0, fmt.Errorf("agent reference required")
	}
	if strings.EqualFold(ref, "me") {
		if app.Account != nil && app.Account.UserID != 0 {
			return app.Account.UserID, nil
		}
		profile, err := app.Client.Profile().Get()
		if err != nil {
			return 0, fmt.Errorf("cannot resolve 'me': %w", err)
		}
		app.rememberUserID(profile.ID)
		return profile.ID, nil
	}
	if id, err := strconv.Atoi(ref); err == nil {
		return id, nil
	}
	agents, err := app.Client.Agents().List()
	if err != nil {
		return 0, fmt.Errorf("agent lookup failed: %w", err)
	}
	needle := strings.ToLower(ref)
	matches := make([]sdk.AgentFull, 0, 2)
	for _, a := range agents {
		if strings.Contains(strings.ToLower(a.Name), needle) || strings.HasPrefix(strings.ToLower(a.Email), needle) {
			matches = append(matches, a)
		}
	}
	switch len(matches) {
	case 0:
		return 0, fmt.Errorf("no agent matched %q", ref)
	case 1:
		return matches[0].ID, nil
	default:
		names := make([]string, len(matches))
		for i, m := range matches {
			names[i] = fmt.Sprintf("%s (%d)", m.Name, m.ID)
		}
		return 0, fmt.Errorf("multiple agents matched %q: %s", ref, strings.Join(names, ", "))
	}
}

func senderName(conv sdk.Conversation) string {
	if conv.Meta.Sender == nil {
		return ""
	}
	return conv.Meta.Sender.Name
}

func assigneeName(conv sdk.Conversation) string {
	if conv.Meta.Assignee == nil {
		return ""
	}
	return conv.Meta.Assignee.Name
}

func labelsString(labels []string) string {
	if len(labels) == 0 {
		return ""
	}
	return strings.Join(labels, ", ")
}

func messageTypeName(t int) string {
	switch t {
	case 0:
		return "incoming"
	case 1:
		return "outgoing"
	case 2:
		return "activity"
	default:
		return strconv.Itoa(t)
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

func formatTimestamp(ts int64) string {
	if ts == 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04")
}
