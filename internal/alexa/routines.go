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
	// Phrases are the CustomUtterance phrases that start the routine.
	Phrases []string
	// Sequence is the routine's stored sequence, as Amazon sent it.
	Sequence json.RawMessage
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
	out := make([]Routine, 0, len(list))
	for _, raw := range list {
		var w wireRoutine
		if err := decodeLenient(raw, &w); err != nil {
			return nil, nil, fmt.Errorf("GET /api%s: unexpected routine shape: %w", path, err)
		}
		r := Routine{AutomationID: string(w.AutomationID), Name: string(w.Name), Status: string(w.Status), Sequence: w.Sequence}
		for _, t := range w.Triggers {
			r.Triggers = append(r.Triggers, t.describe())
			r.Phrases = append(r.Phrases, t.phrases()...)
		}
		out = append(out, r)
	}
	return out, body, nil
}

type wireRoutine struct {
	AutomationID flexString      `json:"automationId"`
	Name         flexString      `json:"name"`
	Status       flexString      `json:"status"`
	Triggers     []wireTrigger   `json:"triggers"`
	Sequence     json.RawMessage `json:"sequence"`
}

type wireTrigger struct {
	Type    flexString `json:"type"`
	Payload struct {
		Utterance  flexString   `json:"utterance"`
		Utterances []flexString `json:"utterances"`
	} `json:"payload"`
}

// describe gives the trigger type and, for CustomUtterance, the phrase(s)
// that start the routine.
func (t wireTrigger) describe() string {
	typ := string(t.Type)
	if typ == "" {
		typ = "?"
	}
	if typ != "CustomUtterance" {
		return typ
	}
	phrases := t.phrases()
	if len(phrases) == 0 {
		return typ
	}
	return typ + ` "` + strings.Join(phrases, `" / "`) + `"`
}

// phrases are the phrases of a CustomUtterance trigger; none for any other.
func (t wireTrigger) phrases() []string {
	if t.Type != "CustomUtterance" {
		return nil
	}
	var out []string
	if t.Payload.Utterance != "" {
		out = append(out, string(t.Payload.Utterance))
	}
	for _, u := range t.Payload.Utterances {
		if u != "" {
			out = append(out, string(u))
		}
	}
	return out
}

// ResolveRoutine picks the routine arg names: its exact automation id, or
// its exact name or one of its phrases in any case, as alexapy's
// run_routine matches.
func ResolveRoutine(arg string, rs []Routine) (Routine, error) {
	cands := make([]Candidate, len(rs))
	for i, r := range rs {
		cands[i] = Candidate{IDs: []string{r.AutomationID}, Names: append([]string{r.Name}, r.Phrases...), Label: r.Name}
	}
	i, err := Resolve("routine", arg, cands, MatchExact)
	if err != nil {
		return Routine{}, err
	}
	return rs[i], nil
}

// DeleteRoutine deletes an automation. Experimental: the input shape
// {automationId} is a guess.
func (c *Client) DeleteRoutine(ctx context.Context, automationID string) (json.RawMessage, error) {
	vars := map[string]any{"input": map[string]string{"automationId": automationID}}
	return c.mutate(ctx, "deleteAutomation", mutationDeleteAutomation, vars, "deleteAutomation", "automationId")
}
