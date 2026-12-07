package alexa

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// SkillsPath is the "Your Skills" page on the skills-store host. It answers
// JSON only with SkillsAccept; with Accept: application/json it returns
// HTTP 400 and an empty body. alexa-remote2 (getSkills) and alexapy
// (get_skills, SKILLS_STORE_ACCEPT) send the same request.
const (
	SkillsPath   = "/app/secure/your-skills-page?deviceType=app"
	SkillsAccept = "application/vnd+amazon.uitoolkit+json;ns=1;fl=0"
)

// Skill is one skill from the Your Skills page.
type Skill struct {
	ID    string
	Name  string
	Stage string
	// Types are productDetails.skillTypes, such as CUSTOM or SMART_HOME.
	Types []string
	// Invocation is the phrase that opens the skill, such as "jeopardy".
	Invocation string
	// Enabled is true when entitlementStatus is "entitled".
	Enabled bool
	// AccountLinked is nil when the page does not say.
	AccountLinked *bool
	// EnabledAt is enablementLastUpdatedTime, zero when absent.
	EnabledAt time.Time
}

// SkillsPage is what Skills returns.
type SkillsPage struct {
	Skills []Skill
	// Raw is the page body, for --raw.
	Raw []byte
	// Secrets are the values of every csrf field on the page, such as the
	// tokenData block's csrfToken. Callers must keep them out of output.
	Secrets []string
}

// skillsBase is https://skills-store.<domain>, or the client's own base URL
// when --base-url replaced https://alexa.<domain> (a test server or proxy).
func (c *Client) skillsBase() string {
	if c.baseURL == "https://alexa."+c.domain {
		return "https://skills-store." + c.domain
	}
	return c.baseURL
}

// Skills reads the account's skills from the skills-store Your Skills page:
// GET https://skills-store.<domain>/app/secure/your-skills-page?deviceType=app
// with SkillsAccept and the same cookies, but no csrf header. The body is a
// JSON array of blocks; the products are in the block "data", content id
// "skillsPageData", contents.products.
func (c *Client) Skills(ctx context.Context) (SkillsPage, error) {
	base := c.skillsBase()
	body, err := c.send(ctx, base, http.MethodGet, SkillsPath, nil, true, headers{accept: SkillsAccept, page: true})
	page := SkillsPage{Raw: body, Secrets: csrfValues(body)}
	if err != nil {
		return page, err
	}
	var blocks []struct {
		Block    flexString `json:"block"`
		Contents []struct {
			ID       flexString      `json:"id"`
			Contents json.RawMessage `json:"contents"`
		} `json:"contents"`
	}
	if err := decodeLenient(body, &blocks); err != nil {
		return page, fmt.Errorf("GET %s%s: response is not the JSON block list", base, SkillsPath)
	}
	found := false
	for _, b := range blocks {
		if b.Block != "data" {
			continue
		}
		for _, ct := range b.Contents {
			if ct.ID != "skillsPageData" {
				continue
			}
			found = true
			var data struct {
				Products []wireSkill `json:"products"`
			}
			if err := decodeLenient(ct.Contents, &data); err != nil {
				return page, fmt.Errorf("GET %s%s: unexpected skillsPageData shape: %w", base, SkillsPath, err)
			}
			for _, p := range data.Products {
				page.Skills = append(page.Skills, p.skill())
			}
		}
	}
	if !found {
		return page, fmt.Errorf("GET %s%s: the page has no skillsPageData block", base, SkillsPath)
	}
	return page, nil
}

type wireSkill struct {
	Title    flexString `json:"title"`
	Metadata struct {
		SkillID flexString `json:"skillId"`
		Stage   flexString `json:"stage"`
	} `json:"productMetadata"`
	Details struct {
		SkillTypes []flexString `json:"skillTypes"`
		Invocation flexString   `json:"invocationPhrase"`
	} `json:"productDetails"`
	Entitlement struct {
		Status        flexString `json:"entitlementStatus"`
		AccountLinked optBool    `json:"accountLinked"`
		UpdatedAt     flexString `json:"enablementLastUpdatedTime"`
	} `json:"entitlementInfo"`
}

func (w wireSkill) skill() Skill {
	s := Skill{ID: string(w.Metadata.SkillID), Name: string(w.Title), Stage: string(w.Metadata.Stage),
		Invocation: string(w.Details.Invocation), Enabled: strings.EqualFold(string(w.Entitlement.Status), "entitled"),
		AccountLinked: w.Entitlement.AccountLinked.ptr(), EnabledAt: parseTime(string(w.Entitlement.UpdatedAt))}
	for _, t := range w.Details.SkillTypes {
		if t != "" {
			s.Types = append(s.Types, string(t))
		}
	}
	return s
}

// csrfValues returns every string value, anywhere in a JSON document, whose
// key contains "csrf" in any case.
func csrfValues(body []byte) []string {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return nil
	}
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch n := v.(type) {
		case []any:
			for _, x := range n {
				walk(x)
			}
		case map[string]any:
			for k, x := range n {
				if s, ok := x.(string); ok && strings.Contains(strings.ToLower(k), "csrf") && s != "" {
					out = append(out, s)
					continue
				}
				walk(x)
			}
		}
	}
	walk(v)
	return out
}

// IsSkillID reports whether arg is shaped like a skill id: amzn1.ask.skill.…
// or the legacy amzn1.echo-sdk-ams.app.….
func IsSkillID(arg string) bool {
	return strings.HasPrefix(arg, "amzn1.ask.skill.") || strings.HasPrefix(arg, "amzn1.echo-sdk-ams.app.")
}

// ResolveSkill picks the skill arg names: its id, or its name or invocation
// phrase, whole or a unique part, in any case.
func ResolveSkill(arg string, skills []Skill) (Skill, error) {
	cands := make([]Candidate, len(skills))
	for i, s := range skills {
		cands[i] = Candidate{IDs: []string{s.ID}, Names: []string{s.Name, s.Invocation}, Label: s.Name}
	}
	i, err := Resolve("skill", arg, cands, MatchSubstring)
	if err != nil {
		return Skill{}, err
	}
	return skills[i], nil
}
