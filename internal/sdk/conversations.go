package sdk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type ConversationsService struct {
	client *Client
}

type Conversation struct {
	ID                   int                    `json:"id"`
	AccountID            int                    `json:"account_id"`
	InboxID              int                    `json:"inbox_id"`
	Status               string                 `json:"status"`
	Priority             *string                `json:"priority"`
	MessagesCount        int                    `json:"messages_count"`
	UnreadCount          int                    `json:"unread_count,omitempty"`
	CreatedAt            int64                  `json:"created_at"`
	Timestamp            int64                  `json:"timestamp"`
	LastActivityAt       int64                  `json:"last_activity_at"`
	ContactLastSeenAt    int64                  `json:"contact_last_seen_at"`
	AgentLastSeenAt      int64                  `json:"agent_last_seen_at"`
	SnoozedUntil         *UnixTime              `json:"snoozed_until"`
	Meta                 ConversationMeta       `json:"meta"`
	Labels               []string               `json:"labels"`
	AdditionalAttributes map[string]interface{} `json:"additional_attributes"`
	Messages             []Message              `json:"messages"`
}

// UnixTime is a time in Unix seconds. It also reads ISO 8601 strings, because
// Chatwoot returns snoozed_until as a string while its API spec says number.
type UnixTime int64

func (u *UnixTime) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var t time.Time
		if err := json.Unmarshal(data, &t); err != nil {
			return err
		}
		*u = UnixTime(t.Unix())
		return nil
	}
	return json.Unmarshal(data, (*int64)(u))
}

type ConversationMeta struct {
	Sender   *Contact `json:"sender"`
	Assignee *Agent   `json:"assignee"`
	Team     *Team    `json:"team"`
	Channel  string   `json:"channel"`
}

type Contact struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	Phone      string `json:"phone_number"`
	Thumbnail  string `json:"thumbnail"`
	Identifier string `json:"identifier"`
}

type Agent struct {
	ID                 int    `json:"id"`
	Name               string `json:"name"`
	Email              string `json:"email"`
	Thumbnail          string `json:"thumbnail"`
	AvailabilityStatus string `json:"availability_status"`
}

type Team struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type Inbox struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type ConversationsListResponse struct {
	Data struct {
		Meta struct {
			AllCount        int `json:"all_count"`
			AssignedCount   int `json:"assigned_count"`
			UnassignedCount int `json:"unassigned_count"`
			MineCount       int `json:"mine_count"`
		} `json:"meta"`
		Payload []Conversation `json:"payload"`
	} `json:"data"`
}

type ListOptions struct {
	Status       string
	InboxID      int
	AssigneeType string
	TeamID       int
	Query        string
	Page         int
	Labels       []string
	SortBy       string
}

func (s *ConversationsService) List(opts ListOptions) (*ConversationsListResponse, error) {
	params := url.Values{}

	if opts.Status != "" {
		params.Set("status", opts.Status)
	}
	if opts.InboxID > 0 {
		params.Set("inbox_id", strconv.Itoa(opts.InboxID))
	}
	if opts.AssigneeType != "" {
		params.Set("assignee_type", opts.AssigneeType)
	}
	if opts.TeamID > 0 {
		params.Set("team_id", strconv.Itoa(opts.TeamID))
	}
	if opts.Query != "" {
		params.Set("q", opts.Query)
	}
	if opts.Page > 0 {
		params.Set("page", strconv.Itoa(opts.Page))
	}
	if len(opts.Labels) > 0 {
		// Rails keeps only the last value of a repeated labels key.
		// A comma-separated value is read as a list.
		params.Set("labels", strings.Join(opts.Labels, ","))
	}

	var resp ConversationsListResponse
	if err := s.client.Get("/conversations", params, &resp); err != nil {
		return nil, err
	}

	return &resp, nil
}

func (s *ConversationsService) Get(id int) (*Conversation, error) {
	var conv Conversation
	if err := s.client.Get(fmt.Sprintf("/conversations/%d", id), nil, &conv); err != nil {
		return nil, err
	}
	return &conv, nil
}

type ToggleStatusRequest struct {
	Status       string `json:"status"`
	SnoozedUntil *int64 `json:"snoozed_until,omitempty"`
}

type ToggleStatusResponse struct {
	Success        bool   `json:"success"`
	CurrentStatus  string `json:"current_status"`
	ConversationID int    `json:"conversation_id"`
}

func (s *ConversationsService) ToggleStatus(id int, status string, snoozedUntil *int64) (*ToggleStatusResponse, error) {
	body := ToggleStatusRequest{
		Status:       status,
		SnoozedUntil: snoozedUntil,
	}

	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Payload ToggleStatusResponse `json:"payload"`
	}
	if err := s.client.Post(fmt.Sprintf("/conversations/%d/toggle_status", id), bytes.NewReader(jsonBody), &resp); err != nil {
		return nil, err
	}

	return &resp.Payload, nil
}

type AssignRequest struct {
	AssigneeID *int `json:"assignee_id,omitempty"`
	TeamID     int  `json:"team_id,omitempty"`
}

// Assign updates the conversation's assignee and/or team. Pass a nil
// assigneeID to leave the agent assignment untouched (e.g. team-only
// assignment). Pass a pointer to 0 to explicitly unassign the agent.
//
// Chatwoot ignores team_id when a request also has assignee_id, so setting both
// takes two requests. The team goes first because a team change can replace the
// assignee.
func (s *ConversationsService) Assign(id int, assigneeID *int, teamID int) (*User, error) {
	if assigneeID == nil || teamID == 0 {
		return s.assign(id, AssignRequest{AssigneeID: assigneeID, TeamID: teamID})
	}
	if _, err := s.assign(id, AssignRequest{TeamID: teamID}); err != nil {
		return nil, err
	}
	user, err := s.assign(id, AssignRequest{AssigneeID: assigneeID})
	if err != nil {
		return nil, fmt.Errorf("team %d was assigned, but agent %d was not: %w", teamID, *assigneeID, err)
	}
	return user, nil
}

func (s *ConversationsService) assign(id int, body AssignRequest) (*User, error) {
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	var user User
	if err := s.client.Post(fmt.Sprintf("/conversations/%d/assignments", id), bytes.NewReader(jsonBody), &user); err != nil {
		return nil, err
	}

	// Chatwoot does not reject an unknown agent id. It removes the assignee and
	// answers with null, which decodes to an empty user.
	if body.AssigneeID != nil && *body.AssigneeID != 0 && user.ID == 0 {
		return nil, fmt.Errorf("agent %d not found; conversation %d is now unassigned", *body.AssigneeID, id)
	}

	return &user, nil
}

func (s *ConversationsService) Unassign(id int) error {
	// Chatwoot treats assignee_id: 0 (not null) as the unassign signal.
	zero := 0
	body := AssignRequest{AssigneeID: &zero}
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return s.client.Post(fmt.Sprintf("/conversations/%d/assignments", id), bytes.NewReader(jsonBody), nil)
}

type UpdatePriorityRequest struct {
	Priority *string `json:"priority"`
}

// UpdatePriority sets the conversation priority. Accepted values:
// "urgent", "high", "medium", "low". Pass "" to clear (sends JSON null).
func (s *ConversationsService) UpdatePriority(id int, priority string) error {
	req := UpdatePriorityRequest{}
	if priority != "" {
		req.Priority = &priority
	}
	jsonBody, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return s.client.Post(fmt.Sprintf("/conversations/%d/toggle_priority", id), bytes.NewReader(jsonBody), nil)
}
