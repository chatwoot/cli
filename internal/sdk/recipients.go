package sdk

import (
	"regexp"
	"slices"
	"strings"
)

const messageTypeIncoming = 0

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
		return email == conversationContact ||
			email == inboxEmail ||
			email == forwardToEmail ||
			replyAddressPattern.MatchString(email)
	})

	return Recipients{To: uniqueEmails(to), CC: uniqueEmails(cc), BCC: uniqueEmails(bcc)}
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
