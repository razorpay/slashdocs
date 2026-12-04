package safety

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/razorpay/slashdocs/api/internal/systemone"
)

// fakeModel answers each part with answer(state), and counts the calls. A
// fakeModel with no answer does not answer until the caller gives up.
type fakeModel struct {
	answer func(state string) (Answers, int)
	calls  atomic.Int32
}

func (f *fakeModel) checker(t *testing.T, timeout time.Duration) *Checker {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		// The server sees that the caller gave up only after it reads the body.
		body, err := io.ReadAll(r.Body)
		if f.answer == nil {
			<-r.Context().Done()
			return
		}
		var in struct {
			State     string                    `json:"state"`
			Questions map[string]map[string]any `json:"questions"`
		}
		if err != nil || json.Unmarshal(body, &in) != nil || in.Questions["incident"] == nil || in.Questions["secrets"] == nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		a, status := f.answer(in.State)
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{
			"incident": map[string]any{"noul": a.Incident},
			"secrets":  map[string]any{"noul": a.Secrets},
		}})
	}))
	t.Cleanup(srv.Close)
	model, err := systemone.New(systemone.Config{URL: srv.URL + "/v1/systemone", APIKey: "key", Models: []string{"mash-s1-dot1"}, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{
		Model:                model,
		IncidentInstructions: DefaultIncidentInstructions, SecretsInstructions: DefaultSecretsInstructions,
		Threshold: 0.8, Timeout: timeout, MaxParts: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func answer(a Answers) func(string) (Answers, int) {
	return func(string) (Answers, int) { return a, http.StatusOK }
}

func TestCheck(t *testing.T) {
	long := strings.Repeat("word ", partRunes/5) // with "breach", two parts
	for _, tc := range []struct {
		name                      string
		text                      string
		answer                    func(string) (Answers, int)
		wantIncident, wantSecrets bool
		wantErr                   bool
		wantCalls                 int32
	}{
		{"incident", "we found an attacker", answer(Answers{Incident: 0.93}), true, false, false, 1},
		{"secret", "the password is hunter2", answer(Answers{Secrets: 0.9}), false, true, false, 1},
		{"neither", "lunch menu", answer(Answers{Incident: 0.02, Secrets: 0.1}), false, false, false, 1},
		{"empty text", "  ", nil, false, false, false, 0},
		{"model fails", "text", func(string) (Answers, int) { return Answers{}, 500 }, false, false, true, 1},
		{"one part is an incident and one fails", long + "breach", func(s string) (Answers, int) {
			if strings.Contains(s, "breach") {
				return Answers{Incident: 0.9}, 200
			}
			return Answers{}, 500
		}, true, false, true, 2},
		{"too many parts", strings.Repeat("word ", partRunes), nil, true, false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeModel{answer: tc.answer}
			r, err := f.checker(t, time.Second).Check(context.Background(), tc.text)
			if answered := r.Highest != (Answers{}); answered != slices.Equal(r.Models, []string{"mash-s1-dot1"}) {
				t.Fatalf("Check answered by %v, with answers %+v", r.Models, r.Highest)
			}
			if r.Incident != tc.wantIncident || r.Secrets != tc.wantSecrets || (err != nil) != tc.wantErr || f.calls.Load() != tc.wantCalls {
				t.Fatalf("Check = (%+v, %v) with %d calls, want incident %v, secrets %v, error %v, %d calls",
					r, err, f.calls.Load(), tc.wantIncident, tc.wantSecrets, tc.wantErr, tc.wantCalls)
			}
		})
	}
}

func TestCheckStopsAtTheTimeout(t *testing.T) {
	f := &fakeModel{}
	started := time.Now()
	r, err := f.checker(t, 50*time.Millisecond).Check(context.Background(), "text")
	if err == nil || r.Incident || r.Secrets || time.Since(started) > 500*time.Millisecond {
		t.Fatalf("Check = (%+v, %v) after %v, want a timeout error soon", r, err, time.Since(started))
	}
}

func TestNewRefusesUnsafeConfig(t *testing.T) {
	model, err := systemone.New(systemone.Config{URL: "https://model.example/v1/systemone", APIKey: "key", Models: []string{"m"}})
	if err != nil {
		t.Fatal(err)
	}
	good := Config{Model: model, IncidentInstructions: "q", SecretsInstructions: "s", Threshold: 0.8, Timeout: time.Second, MaxParts: 8}
	for name, change := range map[string]func(*Config){
		"no model":             func(c *Config) { c.Model = nil },
		"threshold of 1":       func(c *Config) { c.Threshold = 1 },
		"no incident question": func(c *Config) { c.IncidentInstructions = "" },
		"no secrets question":  func(c *Config) { c.SecretsInstructions = "" },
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

func TestSplitKeepsEveryWord(t *testing.T) {
	text := strings.Repeat("ab cd ", 10)
	parts := split(text, 7, 100)
	if strings.Join(parts, " ") != strings.TrimSpace(text) {
		t.Fatalf("split lost text: %q", parts)
	}
	for _, p := range parts {
		if len([]rune(p)) > 7 {
			t.Fatalf("part %q is longer than 7 runes", p)
		}
	}
}
