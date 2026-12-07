// Package systemone is a client for decision models with the System One API
// (POST /v1/systemone), such as the in-house mash-s1-dot1 and TypeSafe's
// Jev. A decision model answers typed questions about a text with
// probabilities, not with text.
package systemone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
)

// Config configures a Client. All fields but Client are required.
type Config struct {
	// URL is the full endpoint, for example https://host/v1/systemone. A
	// gateway can put a route before /v1/systemone.
	URL    string
	APIKey string
	// Models are the decision models that answer, in order of preference. A
	// model gets the call only when the model before it fails.
	Models []string
	// Client sends the calls. Nil uses a new client. The context of each
	// call sets its time limit.
	Client *http.Client
}

// Client asks a decision model questions.
type Client struct{ cfg Config }

// New checks cfg and returns a Client.
func New(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	switch {
	case err != nil || u.Scheme != "https" || u.Host == "":
		return nil, errors.New("the System One URL must be an https URL")
	case cfg.APIKey == "":
		return nil, errors.New("the System One endpoint needs an API key")
	case len(cfg.Models) == 0 || slices.Contains(cfg.Models, ""):
		return nil, errors.New("the System One endpoint needs a model")
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{}
	}
	return &Client{cfg: cfg}, nil
}

type question struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
}

// Noul asks yes/no questions about state. questions maps the name of each
// question to its instructions. The answer maps each name to the probability
// that the answer is yes, and model names the model that answered. When a
// model fails, Noul asks the next model, while ctx has time.
func (c *Client) Noul(ctx context.Context, state string, questions map[string]string) (answers map[string]float64, model string, err error) {
	var errs []error
	for _, model := range c.cfg.Models {
		answers, err := c.noul(ctx, model, state, questions)
		if err == nil {
			return answers, model, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", model, err))
		if ctx.Err() != nil {
			break
		}
	}
	return nil, "", errors.Join(errs...)
}

// noul asks model all the questions in one call.
func (c *Client) noul(ctx context.Context, model, state string, questions map[string]string) (map[string]float64, error) {
	wire := make(map[string]question, len(questions))
	for name, instructions := range questions {
		wire[name] = question{Type: "noul", Instructions: instructions}
	}
	body, err := json.Marshal(map[string]any{"state": state, "model": model, "questions": wire})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.cfg.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, fmt.Errorf("decision model returned HTTP %d", res.StatusCode)
	}
	var out struct {
		Answers map[string]struct {
			Noul *float64 `json:"noul"`
		} `json:"answers"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decision model response: %w", err)
	}
	answers := make(map[string]float64, len(questions))
	for name := range questions {
		p := out.Answers[name].Noul
		if p == nil {
			return nil, fmt.Errorf("decision model response has no answer to %q", name)
		}
		answers[name] = *p
	}
	return answers, nil
}
