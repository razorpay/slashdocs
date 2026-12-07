// Package secretscan finds secrets, such as API keys and private keys, in a
// document before it is stored. The CLI and the server use the same patterns.
// A finding names the kind of secret and its line, and never holds the
// secret itself, so it is safe to log and to show.
package secretscan

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
)

// Finding is one secret in a document. Line is 0 when the place of the
// secret is not known.
type Finding struct {
	Kind string `json:"kind"`
	Line int    `json:"line,omitempty"`
}

// kinds names the secret that each group of secrets matches, in group order.
// Each pattern matches a format with a fixed prefix, so that text about
// secrets, such as documentation, rarely matches.
var kinds = []struct{ name, pattern string }{
	{"AWS access key", `\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`},
	{"GitHub token", `\b(?:gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{82})\b`},
	{"Slack token", `\bxox[abposr]-[A-Za-z0-9-]{10,}`},
	{"Slack webhook URL", `https://hooks\.slack\.com/services/T[A-Z0-9]+/B[A-Z0-9]+/[A-Za-z0-9]{20,}`},
	{"private key", `-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----`},
	{"Razorpay live key", `\brzp_live_[A-Za-z0-9]{14,}\b`},
	{"Stripe live key", `\b[rs]k_live_[A-Za-z0-9]{20,}\b`},
	{"Google API key", `\bAIza[0-9A-Za-z_-]{35}\b`},
	{"Anthropic API key", `\bsk-ant-[A-Za-z0-9_-]{32,}`},
	{"OpenAI API key", `\bsk-(?:proj|svcacct|admin)-[A-Za-z0-9_-]{32,}`},
}

// secrets matches every kind in one pass: group i+1 matches kinds[i].
var secrets = func() *regexp.Regexp {
	groups := make([]string, len(kinds))
	for i, k := range kinds {
		groups[i] = "(" + k.pattern + ")"
	}
	return regexp.MustCompile(strings.Join(groups, "|"))
}()

// Scan returns the secrets in doc that base does not have, in order. Thus a
// secret that a person already chose to keep is not reported again in each
// later version. base is nil for a new document.
func Scan(base, doc []byte) []Finding {
	kept := map[string]bool{}
	for _, m := range secrets.FindAll(base, -1) {
		kept[string(m)] = true
	}
	var findings []Finding
	line, counted := 1, 0
	for _, m := range secrets.FindAllSubmatchIndex(doc, -1) {
		if kept[string(doc[m[0]:m[1]])] {
			continue
		}
		line += bytes.Count(doc[counted:m[0]], []byte("\n"))
		counted = m[0]
		findings = append(findings, Finding{Kind: kindOf(m), Line: line})
	}
	return findings
}

// kindOf names the kind whose group matched in the submatch indexes m.
func kindOf(m []int) string {
	for i := range kinds {
		if m[2*(i+1)] >= 0 {
			return kinds[i].name
		}
	}
	return "secret"
}

// Describe lists findings for a person, for example
// "AWS access key on line 3, private key on line 10".
func Describe(findings []Finding) string {
	parts := make([]string, len(findings))
	for i, f := range findings {
		parts[i] = f.Kind
		if f.Line > 0 {
			parts[i] += fmt.Sprintf(" on line %d", f.Line)
		}
	}
	return strings.Join(parts, ", ")
}
