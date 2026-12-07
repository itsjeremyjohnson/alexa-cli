package alexa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The behaviors API runs an ad hoc routine: a Sequence whose start node is
// one operation, or a SerialNode of several. The node shapes come from
// alexa-remote2 (createSequenceNode, sendSequenceCommand) and alexapy
// (send_sequence, run_behavior, send_announcement); Amazon does not
// document them. Every node is experimental.

const (
	sequenceType   = "com.amazon.alexa.behaviors.model.Sequence"
	serialNodeType = "com.amazon.alexa.behaviors.model.SerialNode"
	opNodeType     = "com.amazon.alexa.behaviors.model.OpaquePayloadOperationNode"
	previewPath    = "/behaviors/preview"
)

// SpeakLimit is the longest text Alexa.Speak takes, in characters, as
// alexa-remote2 enforces.
const SpeakLimit = 250

// Target is the Echo a node runs on.
type Target struct {
	Serial     string
	DeviceType string
	CustomerID string
	Locale     string
}

// Node is one sequence node. Its JSON keys sort, so a marshaled node is
// stable.
type Node map[string]any

func opNode(typ, skillID string, payload map[string]any) Node {
	n := Node{"@type": opNodeType, "type": typ, "operationPayload": payload}
	if skillID != "" {
		n["skillId"] = skillID
	}
	return n
}

func (t Target) payload() map[string]any {
	return map[string]any{"deviceType": t.DeviceType, "deviceSerialNumber": t.Serial, "locale": t.Locale, "customerId": t.CustomerID}
}

var spaces = regexp.MustCompile(` +`)

// TextCommandNode is Alexa.TextCommand: Alexa acts on text as if it were
// spoken to the Echo. The text is lowercased, as alexa-remote2 does.
func TextCommandNode(t Target, text string) (Node, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return nil, errors.New("the text is empty")
	}
	p := t.payload()
	p["text"] = text
	return opNode("Alexa.TextCommand", "amzn1.ask.1p.tellalexa", p), nil
}

// SpeakNode is Alexa.Speak: the Echo says the text without a chime. Runs of
// spaces become one. Text longer than SpeakLimit characters is an error.
func SpeakNode(t Target, text string) (Node, error) {
	text = spaces.ReplaceAllString(strings.TrimSpace(text), " ")
	if text == "" {
		return nil, errors.New("the text is empty")
	}
	if n := utf8.RuneCountInString(text); n > SpeakLimit {
		return nil, fmt.Errorf("the text is %d characters; Alexa.Speak takes at most %d", n, SpeakLimit)
	}
	p := t.payload()
	p["textToSpeak"] = text
	return opNode("Alexa.Speak", "amzn1.ask.1p.saysomething", p), nil
}

// Announcement is what AnnounceNode sends.
type Announcement struct {
	Text string
	// SSML marks Text as SSML; it must start with <speak>.
	SSML bool
	// Title is shown on Echos with a screen.
	Title string
	// Devices are the Echos to announce on. nil means every
	// announcement-capable device on the account, which alexapy sends by
	// leaving target.devices out.
	Devices    []Target
	CustomerID string
	Locale     string
}

var tags = regexp.MustCompile(`<[^>]+>`)

// AnnounceNode is AlexaAnnouncement: a chime, then the text, on one or more
// Echos at once.
func AnnounceNode(a Announcement) (Node, error) {
	text := strings.TrimSpace(a.Text)
	if a.SSML {
		if !strings.HasPrefix(text, "<speak>") {
			return nil, errors.New("SSML text must start with <speak>")
		}
	} else {
		text = spaces.ReplaceAllString(text, " ")
	}
	if text == "" {
		return nil, errors.New("the text is empty")
	}
	typ := "text"
	if a.SSML {
		typ = "ssml"
	}
	target := map[string]any{"customerId": a.CustomerID}
	if a.Devices != nil {
		devs := make([]map[string]string, len(a.Devices))
		for i, d := range a.Devices {
			devs[i] = map[string]string{"deviceSerialNumber": d.Serial, "deviceTypeId": d.DeviceType}
		}
		target["devices"] = devs
	}
	p := map[string]any{
		"customerId":  a.CustomerID,
		"expireAfter": "PT5S",
		"content": []map[string]any{{
			"locale":  a.Locale,
			"display": map[string]string{"title": a.Title, "body": tags.ReplaceAllString(text, "")},
			"speak":   map[string]string{"type": typ, "value": text},
		}},
		"target": target,
	}
	return opNode("AlexaAnnouncement", "amzn1.ask.1p.routines.messaging", p), nil
}

// VolumeNode is Alexa.DeviceControls.Volume: it sets the Echo's speaker volume,
// 0 to 100.
func VolumeNode(t Target, level int) (Node, error) {
	if level < 0 || level > 100 {
		return nil, fmt.Errorf("volume %d is not between 0 and 100", level)
	}
	p := t.payload()
	p["value"] = level
	return opNode("Alexa.DeviceControls.Volume", "amzn1.ask.1p.alexadevicecontrols", p), nil
}

// SkillLaunchNode is Alexa.Operation.SkillConnections.Launch: it opens a skill
// on the Echo, as alexa-remote2's "skill" node and alexapy's run_skill do.
func SkillLaunchNode(t Target, skillID string) (Node, error) {
	if skillID == "" {
		return nil, errors.New("the skill id is empty")
	}
	p := map[string]any{
		"targetDevice":      map[string]string{"deviceType": t.DeviceType, "deviceSerialNumber": t.Serial},
		"locale":            t.Locale,
		"customerId":        t.CustomerID,
		"connectionRequest": map[string]any{"uri": "connection://AMAZON.Launch/" + skillID, "input": map[string]any{}},
	}
	return opNode("Alexa.Operation.SkillConnections.Launch", skillID, p), nil
}

// Sequence renders nodes as the sequenceJson string: one node is the start
// node, and several run one after another in a SerialNode.
func Sequence(nodes ...Node) (string, error) {
	if len(nodes) == 0 {
		return "", errors.New("the sequence has no nodes")
	}
	var start any = nodes[0]
	if len(nodes) > 1 {
		start = map[string]any{"@type": serialNodeType, "nodesToExecute": nodes}
	}
	return marshalSequence(start)
}

// marshalSequence renders a Sequence with startNode start. It does not
// escape <, > and & (SSML keeps its tags readable in --dry-run).
func marshalSequence(start any) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"@type": sequenceType, "startNode": start}); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// RunSequence posts sequenceJson to /api/behaviors/preview as a PREVIEW
// behavior, as both alexa-remote2 and alexapy do, and returns Amazon's
// body. A 2xx response means Amazon accepted the sequence; whether the
// Echo carried it out is not confirmed by the response.
func (c *Client) RunSequence(ctx context.Context, sequenceJSON string) ([]byte, error) {
	body := struct {
		BehaviorID   string `json:"behaviorId"`
		SequenceJSON string `json:"sequenceJson"`
		Status       string `json:"status"`
	}{"PREVIEW", sequenceJSON, "ENABLED"}
	return c.REST(ctx, http.MethodPost, previewPath, body)
}

// Placeholders that stored routines carry for "the Echo you spoke to".
var placeholders = map[string]string{
	"deviceType":         "ALEXA_CURRENT_DEVICE_TYPE",
	"deviceTypeId":       "ALEXA_CURRENT_DEVICE_TYPE",
	"deviceSerialNumber": "ALEXA_CURRENT_DSN",
	"locale":             "ALEXA_CURRENT_LOCALE",
	"customerId":         "ALEXA_CUSTOMER_ID",
}

// RoutineSequence prepares a stored routine's sequence to run, as alexapy's
// run_routine does: it takes sequence.startNode and replaces the
// ALEXA_CURRENT_* and ALEXA_CUSTOMER_ID placeholders with t's values. t
// may be nil when the routine has no placeholders. It returns the
// sequenceJson and the operation types the routine runs, in order.
func RoutineSequence(sequence json.RawMessage, t *Target) (string, []string, error) {
	var seq map[string]any
	if err := json.Unmarshal(sequence, &seq); err != nil || seq == nil {
		return "", nil, errors.New("the routine has no sequence")
	}
	start, ok := seq["startNode"].(map[string]any)
	if !ok {
		return "", nil, errors.New("the routine's sequence has no startNode")
	}
	values := map[string]string{}
	if t != nil {
		values = map[string]string{"ALEXA_CURRENT_DEVICE_TYPE": t.DeviceType, "ALEXA_CURRENT_DSN": t.Serial,
			"ALEXA_CURRENT_LOCALE": t.Locale, "ALEXA_CUSTOMER_ID": t.CustomerID}
	}
	var types []string
	missing := false
	var walk func(v any)
	walk = func(v any) {
		switch n := v.(type) {
		case []any:
			for _, x := range n {
				walk(x)
			}
		case map[string]any:
			if typ, ok := n["type"].(string); ok && n["@type"] == opNodeType {
				types = append(types, typ)
			}
			for k, x := range n {
				if s, ok := x.(string); ok && placeholders[k] == s {
					if v, ok := values[s]; ok {
						n[k] = v
					} else {
						missing = true
					}
					continue
				}
				walk(x)
			}
		}
	}
	walk(start)
	if missing {
		return "", types, ErrNeedsEcho
	}
	seqJSON, err := marshalSequence(start)
	return seqJSON, types, err
}

// ErrNeedsEcho is returned by RoutineSequence for a routine that acts on
// "the current Echo" when no Echo was given.
var ErrNeedsEcho = errors.New("the routine acts on the Echo it was started from; name one")

// localeByDomain is the locale sent when a device reports none (devices-v2
// returns language null on every device seen live).
var localeByDomain = map[string]string{
	"amazon.com": "en-US", "amazon.ca": "en-CA", "amazon.co.uk": "en-GB", "amazon.com.au": "en-AU",
	"amazon.in": "en-IN", "amazon.de": "de-DE", "amazon.fr": "fr-FR", "amazon.it": "it-IT",
	"amazon.es": "es-ES", "amazon.com.mx": "es-MX", "amazon.com.br": "pt-BR", "amazon.co.jp": "ja-JP",
}

// DefaultLocale is the locale for an Amazon domain, en-US when unknown.
func DefaultLocale(domain string) string {
	if l, ok := localeByDomain[domain]; ok {
		return l
	}
	return "en-US"
}

// TargetOf is the sequence target for an Alexa device. The locale is the
// device's language, else the domain's default; the customer id is the
// device owner's, else customerID.
func (c *Client) TargetOf(d AlexaDevice, customerID string) Target {
	return Target{Serial: d.SerialNumber, DeviceType: d.DeviceType,
		CustomerID: firstNonEmpty(d.DeviceOwnerCustomerID, customerID),
		Locale:     firstNonEmpty(d.Language, DefaultLocale(c.domain))}
}
