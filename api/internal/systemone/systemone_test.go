package systemone

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestNoul(t *testing.T) {
	var got struct {
		State     string              `json:"state"`
		Model     string              `json:"model"`
		Questions map[string]question `json:"questions"`
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" || json.NewDecoder(r.Body).Decode(&got) != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// Jev leaves out the type of each answer.
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "mash-s1-dot1", "answers": map[string]any{"urgent": map[string]any{"noul": 0.92}}})
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL + "/v1/systemone", APIKey: "key", Models: []string{"mash-s1-dot1"}, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}

	answers, model, err := c.Noul(context.Background(), "the site is down", map[string]string{"urgent": "Is it urgent?"})
	if err != nil || answers["urgent"] != 0.92 || model != "mash-s1-dot1" {
		t.Fatalf("Noul = (%v, %q, %v), want urgent 0.92 from mash-s1-dot1", answers, model, err)
	}
	if got.State != "the site is down" || got.Model != "mash-s1-dot1" || got.Questions["urgent"] != (question{Type: "noul", Instructions: "Is it urgent?"}) {
		t.Fatalf("request = %+v", got)
	}
	if _, _, err := c.Noul(context.Background(), "text", map[string]string{"other": "Is it other?"}); err == nil {
		t.Fatal("Noul accepted a response with no answer to the question")
	}
}

func TestNoulAsksTheSecondaryModelWhenThePrimaryFails(t *testing.T) {
	var asked []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		asked = append(asked, in.Model)
		if in.Model == "primary" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"q": map[string]any{"noul": 0.4}}})
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL, APIKey: "key", Models: []string{"primary", "secondary"}, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	answers, model, err := c.Noul(context.Background(), "text", map[string]string{"q": "?"})
	if err != nil || answers["q"] != 0.4 || model != "secondary" || !slices.Equal(asked, []string{"primary", "secondary"}) {
		t.Fatalf("Noul = (%v, %q, %v) after asking %v, want 0.4 from secondary after primary", answers, model, err, asked)
	}
}

func TestNoulFailsOnAnErrorStatus(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL, APIKey: "key", Models: []string{"m"}, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Noul(context.Background(), "text", map[string]string{"q": "?"}); err == nil {
		t.Fatal("Noul accepted HTTP 503")
	}
}

func TestNewRefusesUnsafeConfig(t *testing.T) {
	good := Config{URL: "https://model.example/v1/systemone", APIKey: "key", Models: []string{"m", "n"}}
	for name, change := range map[string]func(*Config){
		"plain http":  func(c *Config) { c.URL = "http://model.example/v1/systemone" },
		"no host":     func(c *Config) { c.URL = "https:///v1/systemone" },
		"no key":      func(c *Config) { c.APIKey = "" },
		"no model":    func(c *Config) { c.Models = nil },
		"empty model": func(c *Config) { c.Models = []string{"m", ""} },
	} {
		cfg := good
		change(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: New accepted the config", name)
		}
	}
	if _, err := New(good); err != nil {
		t.Fatalf("New(good) = %v", err)
	}
}
