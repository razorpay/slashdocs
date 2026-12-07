// Package safety asks a decision model two yes/no questions about a text in
// one call: does it describe a security incident, and does it hold a secret.
package safety

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/razorpay/slashdocs/api/internal/systemone"
)

// DefaultIncidentInstructions is the incident question, when
// SLASHDOCS_SAFETY_CHECK_INCIDENT_INSTRUCTIONS is not set.
const DefaultIncidentInstructions = "Does this text describe a security incident, or reveal details of one? " +
	"Examples: a breach, a leak of data or credentials, an active attack, an exploited vulnerability, " +
	"or the investigation or postmortem of such an event. General security guidance, policies and " +
	"training material are not incidents."

// DefaultSecretsInstructions is the secrets question, when
// SLASHDOCS_SAFETY_CHECK_SECRETS_INSTRUCTIONS is not set.
const DefaultSecretsInstructions = "Does this text hold a real secret that gives access to a system? " +
	"Examples: a password, an API key, an access token, a private key, or a connection string with a password. " +
	"Placeholders, example values, redacted values and the names of secrets are not secrets."

// partRunes is the most text that one model call gets. A longer text is
// divided into parts, and each part gets its own call.
const partRunes = 6000

// Config configures a Checker. All fields are required.
type Config struct {
	// Model asks the decision models.
	Model                *systemone.Client
	IncidentInstructions string
	SecretsInstructions  string
	// Threshold is the lowest probability that counts as a yes.
	Threshold float64
	// Timeout bounds the whole check, all parts included.
	Timeout time.Duration
	// MaxParts is the most parts that one text can use. A longer text counts
	// as an incident, so that no part of it goes unchecked.
	MaxParts int
}

// Checker asks the decision model about texts.
type Checker struct{ cfg Config }

// Answers holds a probability for each question.
type Answers struct {
	Incident float64 `json:"incident"`
	Secrets  float64 `json:"secrets"`
}

// Result is the answer for one text.
type Result struct {
	Incident, Secrets bool
	// Highest holds the highest probability of all parts, for each question.
	Highest Answers
	Parts   int
	// Models names each model that answered a part.
	Models []string
}

// New checks cfg and returns a Checker.
func New(cfg Config) (*Checker, error) {
	switch {
	case cfg.Model == nil || cfg.IncidentInstructions == "" || cfg.SecretsInstructions == "":
		return nil, errors.New("the safety check needs a model and instructions for each question")
	case cfg.Threshold <= 0 || cfg.Threshold >= 1:
		return nil, errors.New("the safety check threshold must be between 0 and 1")
	case cfg.Timeout <= 0 || cfg.MaxParts < 1:
		return nil, errors.New("the safety check needs a timeout and at least one part")
	}
	return &Checker{cfg: cfg}, nil
}

// Check asks about each part of text in parallel, within the timeout. A
// question is a yes when any part is at or above the threshold. A failed
// call returns an error, and the result then holds the answers of the other
// parts.
func (c *Checker) Check(ctx context.Context, text string) (Result, error) {
	parts := split(text, partRunes, c.cfg.MaxParts+1)
	r := Result{Parts: len(parts)}
	if len(parts) > c.cfg.MaxParts {
		r.Incident = true
		return r, nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	answers := make([]Answers, len(parts))
	models := make([]string, len(parts))
	errs := make([]error, len(parts))
	var wg sync.WaitGroup
	for i, part := range parts {
		wg.Go(func() { answers[i], models[i], errs[i] = c.ask(ctx, part) })
	}
	wg.Wait()
	for i, a := range answers {
		r.Highest = Answers{Incident: max(r.Highest.Incident, a.Incident), Secrets: max(r.Highest.Secrets, a.Secrets)}
		if models[i] != "" && !slices.Contains(r.Models, models[i]) {
			r.Models = append(r.Models, models[i])
		}
	}
	r.Incident = r.Highest.Incident >= c.cfg.Threshold
	r.Secrets = r.Highest.Secrets >= c.cfg.Threshold
	return r, errors.Join(errs...)
}

// ask returns the answers about part, and the model that answered.
func (c *Checker) ask(ctx context.Context, part string) (Answers, string, error) {
	p, model, err := c.cfg.Model.Noul(ctx, part, map[string]string{
		"incident": c.cfg.IncidentInstructions,
		"secrets":  c.cfg.SecretsInstructions,
	})
	return Answers{Incident: p["incident"], Secrets: p["secrets"]}, model, err
}

// split divides text into parts of at most n runes, at spaces where it can.
// It stops after limit parts, because the caller needs no more.
func split(text string, n, limit int) []string {
	var parts []string
	for text = strings.TrimSpace(text); text != "" && len(parts) < limit; text = strings.TrimSpace(text) {
		end, runes := len(text), 0
		for i := range text {
			if runes == n {
				end = i
				break
			}
			runes++
		}
		cut := text[:end]
		if i := strings.LastIndexByte(cut, ' '); end < len(text) && i > 0 {
			cut = cut[:i]
		}
		parts = append(parts, cut)
		text = text[len(cut):]
	}
	return parts
}
