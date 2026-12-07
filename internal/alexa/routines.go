package alexa

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Routine is one automation from the behaviors API.
type Routine struct {
	AutomationID string
	Name         string
	Status       string
	Triggers     []string
}

// RoutinesPageLimit is the most routines one Routines call returns. The
// behaviors API's paging scheme is not known, so a full page may be
// incomplete.
const RoutinesPageLimit = 1000

// Routines lists routines and returns them with the raw body. Amazon answers
// an account with no routines with HTTP 200 and an empty body; that is
// returned as no routines with the body "[]". Any other body must be a JSON
// array.
func (c *Client) Routines(ctx context.Context) ([]Routine, []byte, error) {
	path := fmt.Sprintf("/behaviors/v2/automations?limit=%d", RoutinesPageLimit)
	body, err := c.REST(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, []byte("[]"), nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, nil, fmt.Errorf("GET /api%s: response is not a JSON array of routines", path)
	}
	var out []Routine
	for _, a := range list {
		r := Routine{
			AutomationID: str(field(a, "automationId")),
			Name:         str(field(a, "name")),
			Status:       str(field(a, "status")),
		}
		for _, t := range items(field(a, "triggers")) {
			r.Triggers = append(r.Triggers, describeTrigger(t))
		}
		out = append(out, r)
	}
	return out, body, nil
}

// describeTrigger gives the trigger type and, for CustomUtterance, the
// phrase(s) that start the routine.
func describeTrigger(t json.RawMessage) string {
	typ := str(field(t, "type"))
	if typ == "" {
		typ = "?"
	}
	if typ != "CustomUtterance" {
		return typ
	}
	var phrases []string
	if u := str(field(t, "payload", "utterance")); u != "" {
		phrases = append(phrases, u)
	}
	for _, u := range items(field(t, "payload", "utterances")) {
		if s := str(u); s != "" {
			phrases = append(phrases, s)
		}
	}
	if len(phrases) == 0 {
		return typ
	}
	return typ + ` "` + strings.Join(phrases, `" / "`) + `"`
}

// DeleteRoutine deletes an automation. Experimental: the input shape
// {automationId} is a guess.
func (c *Client) DeleteRoutine(ctx context.Context, automationID string) (json.RawMessage, error) {
	vars := map[string]any{"input": map[string]string{"automationId": automationID}}
	return c.mutate(ctx, "deleteAutomation", mutationDeleteAutomation, vars, "deleteAutomation", "automationId")
}
