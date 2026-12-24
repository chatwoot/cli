package sdk

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	messageTypeIncoming = 0
	messageTypeOutgoing = 1
)

// replyAddressPattern matches the reply+<conversation uuid>@ addresses that
// Chatwoot generates to receive replies.
var replyAddressPattern = regexp.MustCompile(`(?i)^reply\+([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`)

// Recipients holds the addresses an email reply goes to.
type Recipients struct {
	To  []string
	CC  []string
	BCC []string
}

// ReplyRecipients returns the recipients the dashboard fills in for a reply to
// lastEmail. It is a port of getRecipients in chatwoot/utils (src/email.ts).
// Keep the two in sync.
func ReplyRecipients(lastEmail *Message, conversationContact, inboxEmail, forwardToEmail string) Recipients {
	if lastEmail == nil {
		return Recipients{}
	}

	var to, cc, bcc []string
	isLastEmailFromContact := false

	if lastEmail.MessageType == messageTypeIncoming {
		email, _ := lastEmail.ContentAttributes["email"].(map[string]interface{})
		from := emailList(email["from"])
		isLastEmailFromContact = slices.Contains(from, conversationContact)

		// Reply to the sender and keep everyone else on the email in CC.
		to = from
		cc = append(emailList(email["cc"]), emailList(email["to"])...)
		if !isLastEmailFromContact {
			cc = append(cc, conversationContact)
		}
		bcc = emailList(email["bcc"])
	} else {
		attrs := lastEmail.ContentAttributes
		to = emailList(attrs["to_emails"])
		// An explicit null means the email went to the contact. A missing key
		// or an empty list stays empty, as in the dashboard.
		if value, ok := attrs["to_emails"]; ok && value == nil {
			to = []string{conversationContact}
		}
		cc = emailList(attrs["cc_emails"])
		bcc = emailList(attrs["bcc_emails"])
	}

	// Sending to the inbox's own addresses would create a loop.
	cc = slices.DeleteFunc(cc, func(email string) bool {
		return (isLastEmailFromContact && email == conversationContact) ||
			strings.EqualFold(email, inboxEmail) ||
			strings.EqualFold(email, forwardToEmail) ||
			slices.Contains(to, email) ||
			replyAddressPattern.MatchString(email)
	})
	bcc = slices.DeleteFunc(bcc, func(email string) bool {
		return strings.EqualFold(email, conversationContact) ||
			strings.EqualFold(email, inboxEmail) ||
			strings.EqualFold(email, forwardToEmail) ||
			replyAddressPattern.MatchString(email)
	})

	return Recipients{To: uniqueEmails(to), CC: uniqueEmails(cc), BCC: uniqueEmails(bcc)}
}

// LastEmail returns the email that decides who a reply goes to, or nil if the
// conversation has none. It pages back until it finds one.
func (s *MessagesService) LastEmail() (*Message, error) {
	beforeID := 0
	for {
		resp, err := s.List(beforeID)
		if err != nil {
			return nil, err
		}
		if len(resp.Payload) == 0 {
			return nil, nil
		}
		for _, msg := range slices.Backward(resp.Payload) {
			if msg.decidesRecipients() {
				return &msg, nil
			}
		}
		// Pages are ordered by time, so the first message may not have the
		// lowest ID.
		nextBeforeID := slices.MinFunc(resp.Payload, func(a, b Message) int { return a.ID - b.ID }).ID
		// List ignores IDs below 1, and a server that ignores before sends the
		// same page again. Both would loop forever. Return an error, because nil
		// means the conversation has no email.
		if nextBeforeID <= 0 || (beforeID > 0 && nextBeforeID >= beforeID) {
			return nil, fmt.Errorf("could not load older messages: the server returned an unexpected message ID %d", nextBeforeID)
		}
		beforeID = nextBeforeID
	}
}

// decidesRecipients follows getLastEmailInSelectedChat in the dashboard, which
// ignores private notes and forwarded emails. It also ignores messages without
// recipients. Those are deleted messages, and replies sent through the API
// without to_emails.
func (m *Message) decidesRecipients() bool {
	if m.Private || m.ContentAttributes["forwarded_message_id"] != nil {
		return false
	}
	switch m.MessageType {
	case messageTypeIncoming:
		email, _ := m.ContentAttributes["email"].(map[string]interface{})
		return len(emailList(email["from"])) > 0
	case messageTypeOutgoing:
		return slices.ContainsFunc([]string{"to_emails", "cc_emails", "bcc_emails"}, func(key string) bool {
			return len(emailList(m.ContentAttributes[key])) > 0
		})
	}
	return false
}

// emailList reads a list of addresses from decoded JSON.
func emailList(value interface{}) []string {
	items, _ := value.([]interface{})
	var emails []string
	for _, item := range items {
		if email, ok := item.(string); ok {
			emails = append(emails, email)
		}
	}
	return emails
}

// uniqueEmails drops duplicates and blanks and keeps the order. A blank comes
// from a contact that has no email.
func uniqueEmails(emails []string) []string {
	var unique []string
	for _, email := range emails {
		if email != "" && !slices.Contains(unique, email) {
			unique = append(unique, email)
		}
	}
	return unique
}
