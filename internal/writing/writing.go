package writing

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/manishkumar/outreachcrm/internal/llm"
	"github.com/manishkumar/outreachcrm/internal/models"
	"github.com/manishkumar/outreachcrm/internal/spintax"
)

type Draft struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type Service struct {
	LLM *llm.Client
}

func (s *Service) Generate(ctx context.Context, lead models.Lead) (Draft, error) {
	if s.LLM == nil || !s.LLM.Enabled() {
		return heuristicDraft(lead), nil
	}
	system := `You write cold outreach using the Hyper-Personalization Formula:
1) Mention ONE specific problem from issues/signals (e.g. weak Google reviews, outdated site)
2) Name the business consequence (losing leads / credibility / wasted ad spend)
3) Present a simple fix
4) End with low-friction CTA ("Open to seeing a quick audit?")
Requirements:
- Use Spintax {option1|option2} for 2-4 swaps in subject AND body
- Keep under 120 words
- Sound human, not salesy
Return JSON only: {"subject":"...","body":"..."}`
	user := fmt.Sprintf(`Name: %s
Company: %s
Title: %s
Website: %s
Category: %s
Issues: %s
Premium score: %d
Confidence: %d
Notes: %s`, lead.Name, lead.Company, lead.Title, lead.Website, lead.Category, lead.IssuesJSON, lead.PremiumScore, lead.Confidence, lead.Notes)

	raw, err := s.LLM.Chat(ctx, system, user, true)
	if err != nil {
		return Draft{}, err
	}
	var d Draft
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return Draft{}, err
	}
	if d.Subject == "" || d.Body == "" {
		return heuristicDraft(lead), nil
	}
	return d, nil
}

// SuggestReply drafts a short human follow-up for a positive/neutral inbound reply.
func (s *Service) SuggestReply(ctx context.Context, lead models.Lead, inbound string) (string, error) {
	if s.LLM == nil || !s.LLM.Enabled() {
		name := lead.Name
		if name == "" {
			name = "there"
		}
		return fmt.Sprintf("Thanks %s — glad this resonated. Would a 15-minute walkthrough this week work, or prefer async notes first?", name), nil
	}
	system := `Write a short, warm sales reply (max 80 words) to a positive inbound. Propose one concrete next step. No spintax. Plain text only.`
	user := fmt.Sprintf("Lead: %s (%s)\nTheir message:\n%s", lead.Name, lead.Company, inbound)
	return s.LLM.Chat(ctx, system, user, false)
}

func Expand(subject, body string) (string, string) {
	return spintax.Expand(subject), spintax.Expand(body)
}

func Personalize(subject, body, name string) (string, string) {
	return PersonalizeLead(subject, body, models.Lead{Name: name})
}

// PersonalizeLead substitutes {{name}}, {{company}}, {{website}}, {{title}},
// {{source}} and expands spintax.
func PersonalizeLead(subject, body string, lead models.Lead) (string, string) {
	return PersonalizeLeadVars(subject, body, lead, nil)
}

// PersonalizeLeadVars is PersonalizeLead plus per-send merge fields such as
// "unsubscribe_url". Spintax expands first, so substituted values (URLs,
// company names with braces or pipes) are never read as spintax.
//
// A field with no value is left as written ({{city}} stays {{city}}), so
// UnfilledPlaceholders can catch it and the message is never sent half-filled.
// name/company/website/title keep their long-standing fallbacks.
func PersonalizeLeadVars(subject, body string, lead models.Lead, vars map[string]string) (string, string) {
	subject, body = Expand(subject, body)
	resolve := leadResolver(lead, vars)
	fill := func(s string) string {
		return mergeToken.ReplaceAllStringFunc(s, func(tok string) string {
			key := strings.ToLower(mergeToken.FindStringSubmatch(tok)[1])
			if v, ok := resolve(key); ok {
				return v
			}
			return tok
		})
	}
	return fill(subject), fill(body)
}

// MergeFields lists the built-in merge fields, for docs and the UI.
var MergeFields = []string{
	"name", "company", "website", "title", "source", "unsubscribe_url",
	"city", "state", "region", "address", "pin", "packages", "batch", "contact_page",
	"attr.KEY",
}

var mergeToken = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.\-]+)\s*\}\}`)

// leadResolver returns the value for a merge key, ok=false when it has none.
func leadResolver(lead models.Lead, vars map[string]string) func(string) (string, bool) {
	or := func(v, fallback string) string {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
		return fallback
	}
	name := or(lead.Name, "there")
	fixed := map[string]string{
		"name":    name,
		"company": or(lead.Company, name),
		"website": or(lead.Website, "your site"),
		"title":   or(lead.Title, "there"),
	}
	optional := map[string]string{
		"source": lead.Source, "city": lead.City, "state": lead.State, "region": lead.Region,
		"address": lead.Address, "pin": lead.Pin, "packages": lead.Packages, "batch": lead.Batch,
		"contact_page": lead.ContactPage,
	}
	attrs := map[string]string{}
	for k, v := range lead.Attributes() {
		attrs[strings.ToLower(k)] = v
	}
	nonEmpty := func(v string) (string, bool) {
		v = strings.TrimSpace(v)
		return v, v != ""
	}
	return func(key string) (string, bool) {
		if v, ok := vars[key]; ok {
			return nonEmpty(v)
		}
		if v, ok := fixed[key]; ok {
			return v, true
		}
		if v, ok := optional[key]; ok {
			return nonEmpty(v)
		}
		if k, ok := strings.CutPrefix(key, "attr."); ok {
			return nonEmpty(attrs[k])
		}
		// Short form: {{listing_url}} reads attributes when no field has the name.
		return nonEmpty(attrs[key])
	}
}

// placeholderLeft finds merge or bracket placeholders still in rendered text.
var placeholderLeft = regexp.MustCompile(`\{\{[^{}]*\}\}|\[\[[^\[\]]*\]\]`)

// UnfilledPlaceholders returns every {{…}} or [[…]] left in s, in order, once each.
func UnfilledPlaceholders(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range placeholderLeft.FindAllString(s, -1) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// MissingMergeFields reports, for one lead, every placeholder in the raw
// templates that would stay unfilled — across all spintax options, not just the
// one a random expansion happens to pick. unsubscribe_url is assumed available
// (the sequencer refuses to send without it anyway).
func MissingMergeFields(subject, body string, lead models.Lead) []string {
	resolve := leadResolver(lead, map[string]string{"unsubscribe_url": "x"})
	var out []string
	seen := map[string]bool{}
	for _, tok := range placeholderLeft.FindAllString(subject+"\n"+body, -1) {
		if seen[tok] {
			continue
		}
		seen[tok] = true
		if m := mergeToken.FindStringSubmatch(tok); m != nil && len(m[0]) == len(tok) {
			if _, ok := resolve(strings.ToLower(m[1])); ok {
				continue
			}
		}
		out = append(out, tok)
	}
	return out
}

// AppendComplianceFooter adds "Unsubscribe: <url>" unless the body already
// carries the link (via {{unsubscribe_url}}), then the sender postal address
// when set. Plain text: the HTML part is derived from it.
func AppendComplianceFooter(body, unsubURL, postalAddress string) string {
	var lines []string
	if unsubURL != "" && !strings.Contains(body, unsubURL) {
		lines = append(lines, "Unsubscribe: "+unsubURL)
	}
	if addr := strings.TrimSpace(postalAddress); addr != "" && !strings.Contains(body, addr) {
		lines = append(lines, addr)
	}
	if len(lines) == 0 {
		return body
	}
	return strings.TrimRight(body, "\r\n ") + "\n\n---\n" + strings.Join(lines, "\n")
}

func heuristicDraft(lead models.Lead) Draft {
	issue := "your online presence"
	if lead.IssuesJSON != "" && lead.IssuesJSON != "[]" {
		var issues []string
		_ = json.Unmarshal([]byte(lead.IssuesJSON), &issues)
		if len(issues) > 0 {
			issue = issues[0]
		}
	}
	name := lead.Name
	if name == "" {
		name = "there"
	}
	company := lead.Company
	if company == "" {
		company = name
	}
	return Draft{
		Subject: fmt.Sprintf("{Quick thought|Idea|Notice} for %s", company),
		Body: strings.TrimSpace(fmt.Sprintf(`Hi %s,

{I noticed|Came across} %s at %s — that often means {you're losing leads|prospects bounce} before they reach out.

{We help teams|Our fix is} a simple audit + {fast cleanup|tight landing page} so the right people convert.

{Open to seeing a quick audit?|Want a 2-minute teardown?}

{Best|Thanks},
{Alex|Sam}`, name, issue, company)),
	}
}
