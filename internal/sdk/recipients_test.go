package sdk

import (
	"encoding/json"
	"slices"
	"testing"
)

// These tests mirror test/email.test.ts in chatwoot/utils, which covers the
// getRecipients helper the dashboard uses. Keep the names and cases in sync.

const (
	conversationContact = "contact@example.com"
	inboxEmail          = "inbox@example.com"
	forwardToEmail      = "forwardto@example.com"
)

// emailFields holds the recipient lists of a test email. A field left out is
// an empty list, and nullList sends null.
type emailFields struct {
	from, to, cc, bcc []string
}

var nullList = []string{"<null>"}

func jsonList(list []string) any {
	if slices.Equal(list, nullList) {
		return nil
	}
	if list == nil {
		return []string{}
	}
	return list
}

// decodeMessage builds the message from JSON, so its content attributes have
// the same types as a real API response.
func decodeMessage(t *testing.T, payload map[string]any) *Message {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatal(err)
	}
	return &msg
}

func createIncomingEmail(t *testing.T, f emailFields) *Message {
	t.Helper()
	return decodeMessage(t, map[string]any{
		"message_type": 0,
		"content_attributes": map[string]any{
			"email": map[string]any{
				"from": jsonList(f.from),
				"to":   jsonList(f.to),
				"cc":   jsonList(f.cc),
				"bcc":  jsonList(f.bcc),
			},
		},
	})
}

func createOutgoingEmail(t *testing.T, f emailFields) *Message {
	t.Helper()
	return decodeMessage(t, map[string]any{
		"message_type": 1,
		"content_attributes": map[string]any{
			"to_emails":  jsonList(f.to),
			"cc_emails":  jsonList(f.cc),
			"bcc_emails": jsonList(f.bcc),
		},
	})
}

func getRecipients(lastEmail *Message) Recipients {
	return ReplyRecipients(lastEmail, conversationContact, inboxEmail, forwardToEmail)
}

func assertEqual(t *testing.T, field string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", field, got, want)
	}
}

func assertContains(t *testing.T, field string, got []string, want ...string) {
	t.Helper()
	for _, email := range want {
		if !slices.Contains(got, email) {
			t.Errorf("%s = %q, want it to contain %q", field, got, email)
		}
	}
}

func assertNotContains(t *testing.T, field string, got []string, unwanted string) {
	t.Helper()
	if slices.Contains(got, unwanted) {
		t.Errorf("%s = %q, want it not to contain %q", field, got, unwanted)
	}
}

func TestReplyRecipients_NoLastEmail(t *testing.T) {
	// null and undefined are both nil in Go.
	t.Run("should return empty arrays when lastEmail is nil", func(t *testing.T) {
		result := getRecipients(nil)
		assertEqual(t, "to", result.To, nil)
		assertEqual(t, "cc", result.CC, nil)
		assertEqual(t, "bcc", result.BCC, nil)
	})

	// The TypeScript test passes {}, which the helper treats as outgoing. In
	// Go an unset message type is 0 (incoming), so the type is set here.
	t.Run("should return empty arrays when lastEmail does not have content attributes", func(t *testing.T) {
		result := getRecipients(&Message{MessageType: 1})
		assertEqual(t, "to", result.To, nil)
		assertEqual(t, "cc", result.CC, nil)
		assertEqual(t, "bcc", result.BCC, nil)
	})
}

func TestReplyRecipients_IncomingEmail(t *testing.T) {
	t.Run("Single Recipient/should add the sender to the to field", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}}))
		assertEqual(t, "to", result.To, []string{"sender@example.com"})
	})

	t.Run("Multiple Recipients/should add all senders to the to field", func(t *testing.T) {
		fromEmails := []string{"sender1@example.com", "sender2@example.com"}
		result := getRecipients(createIncomingEmail(t, emailFields{from: fromEmails}))
		assertEqual(t, "to", result.To, fromEmails)
	})

	t.Run("Conversation Contact Handling/should NOT add conversationContact to cc if they sent the last email", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{conversationContact}}))
		assertEqual(t, "cc", result.CC, nil)
	})

	t.Run("Conversation Contact Handling/should add conversationContact to cc if they did NOT send the last email", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}}))
		assertContains(t, "cc", result.CC, conversationContact)
	})

	t.Run("CC Recipients/should add emails in the cc field to the cc array", func(t *testing.T) {
		ccEmails := []string{"cc1@example.com", "cc2@example.com"}
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, cc: ccEmails}))
		assertContains(t, "cc", result.CC, ccEmails...)
	})

	t.Run("To Recipients/should add other to recipients to cc, excluding the inbox email", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{
			from: []string{conversationContact},
			to:   []string{inboxEmail, "teammate@example.com"},
		}))
		assertEqual(t, "to", result.To, []string{conversationContact})
		assertEqual(t, "cc", result.CC, []string{"teammate@example.com"})
	})

	t.Run("To Recipients/should exclude the inbox email from cc regardless of case", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{
			from: []string{conversationContact},
			to:   []string{"INBOX@EXAMPLE.COM"},
		}))
		assertEqual(t, "cc", result.CC, nil)
	})

	t.Run("To Recipients/should not add the sender to cc when they are also in to", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{
			from: []string{"sender@example.com"},
			to:   []string{inboxEmail, "sender@example.com"},
		}))
		assertEqual(t, "to", result.To, []string{"sender@example.com"})
		assertEqual(t, "cc", result.CC, []string{conversationContact})
	})

	t.Run("BCC Recipients/should add emails in the bcc field to the bcc array", func(t *testing.T) {
		bccEmails := []string{"bcc1@example.com", "bcc2@example.com"}
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, bcc: bccEmails}))
		assertContains(t, "bcc", result.BCC, bccEmails...)
	})

	t.Run("BCC Recipients/should remove conversationContact from bcc if present", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{
			from: []string{"sender@example.com"},
			bcc:  []string{"bcc1@example.com", conversationContact},
		}))
		assertNotContains(t, "bcc", result.BCC, conversationContact)
	})

	t.Run("From is Null/should not error when from is null", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: nullList}))
		assertEqual(t, "to", result.To, nil)
	})
}

func TestReplyRecipients_OutgoingEmail(t *testing.T) {
	t.Run("Single Recipient/should add the recipient to the to field", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{to: []string{"recipient@example.com"}}))
		assertEqual(t, "to", result.To, []string{"recipient@example.com"})
		assertEqual(t, "cc", result.CC, nil)
		assertEqual(t, "bcc", result.BCC, nil)
	})

	t.Run("Multiple Recipients/should add all recipients to the to field", func(t *testing.T) {
		toEmails := []string{"recipient1@example.com", "recipient2@example.com"}
		result := getRecipients(createOutgoingEmail(t, emailFields{to: toEmails}))
		assertEqual(t, "to", result.To, toEmails)
	})

	t.Run("CC Recipients/should add emails in the cc_emails field to the cc array", func(t *testing.T) {
		ccEmails := []string{"cc1@example.com", "cc2@example.com"}
		result := getRecipients(createOutgoingEmail(t, emailFields{to: []string{"recipient@example.com"}, cc: ccEmails}))
		assertContains(t, "cc", result.CC, ccEmails...)
	})

	t.Run("BCC Recipients/should add emails in the bcc_emails field to the bcc array", func(t *testing.T) {
		bccEmails := []string{"bcc1@example.com", "bcc2@example.com"}
		result := getRecipients(createOutgoingEmail(t, emailFields{to: []string{"recipient@example.com"}, bcc: bccEmails}))
		assertContains(t, "bcc", result.BCC, bccEmails...)
	})

	t.Run("BCC Recipients/should remove conversationContact from bcc if present", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{
			to:  []string{"recipient@example.com"},
			bcc: []string{"bcc1@example.com", conversationContact},
		}))
		assertNotContains(t, "bcc", result.BCC, conversationContact)
	})

	t.Run("To is Null/should reply to current contact", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{to: nullList}))
		assertEqual(t, "to", result.To, []string{conversationContact})
		assertEqual(t, "cc", result.CC, nil)
	})
}

func TestReplyRecipients_EmailFiltering(t *testing.T) {
	const replyUUIDEmail = "reply+12345678-1234-1234-1234-1234567890ab@example.com"
	tests := []struct {
		name  string
		email string
	}{
		{"should remove inboxEmail from cc", inboxEmail},
		{"should remove forwardToEmail from cc", forwardToEmail},
		{"should remove emails matching the reply UUID pattern from cc", replyUUIDEmail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getRecipients(createIncomingEmail(t, emailFields{
				from: []string{"sender@example.com"},
				cc:   []string{tt.email, "other@example.com"},
			}))
			assertNotContains(t, "cc", result.CC, tt.email)
		})
	}
}

func TestReplyRecipients_Deduplication(t *testing.T) {
	duplicates := []string{"duplicate@example.com", "duplicate@example.com"}

	t.Run("should deduplicate emails in the to field", func(t *testing.T) {
		result := getRecipients(createOutgoingEmail(t, emailFields{to: duplicates}))
		assertEqual(t, "to", result.To, []string{"duplicate@example.com"})
	})

	t.Run("should deduplicate emails in the cc field", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, cc: duplicates}))
		assertEqual(t, "to", result.To, []string{"sender@example.com"})
		assertEqual(t, "cc", result.CC, []string{"duplicate@example.com", "contact@example.com"})
	})

	t.Run("should deduplicate emails in the bcc field", func(t *testing.T) {
		result := getRecipients(createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}, bcc: duplicates}))
		assertEqual(t, "bcc", result.BCC, []string{"duplicate@example.com"})
	})
}

func TestReplyRecipients_ComplexScenarios(t *testing.T) {
	t.Run("should handle multiple recipients, conversationContact, inboxEmail, and forwardToEmail correctly", func(t *testing.T) {
		toEmails := []string{"recipient1@example.com", "recipient2@example.com"}
		result := getRecipients(createOutgoingEmail(t, emailFields{
			to:  toEmails,
			cc:  []string{conversationContact, inboxEmail, "cc1@example.com"},
			bcc: []string{forwardToEmail, "bcc1@example.com", conversationContact},
		}))
		assertEqual(t, "to", result.To, toEmails)
		assertContains(t, "cc", result.CC, "cc1@example.com", conversationContact)
		assertNotContains(t, "cc", result.CC, inboxEmail)
		assertEqual(t, "bcc", result.BCC, []string{"bcc1@example.com"})
	})
}

// This case is not in the TypeScript tests. A contact without an email must
// not add a blank recipient.
func TestReplyRecipients_ContactWithoutEmail(t *testing.T) {
	incoming := createIncomingEmail(t, emailFields{from: []string{"sender@example.com"}})
	result := ReplyRecipients(incoming, "", inboxEmail, forwardToEmail)
	assertEqual(t, "to", result.To, []string{"sender@example.com"})
	assertEqual(t, "cc", result.CC, nil)

	outgoing := createOutgoingEmail(t, emailFields{to: nullList})
	assertEqual(t, "to", ReplyRecipients(outgoing, "", inboxEmail, forwardToEmail).To, nil)
}
