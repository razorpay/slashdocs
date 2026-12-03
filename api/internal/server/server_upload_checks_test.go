package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/repo"
	"github.com/razorpay/slashdocs/api/internal/safety"
	"github.com/razorpay/slashdocs/api/internal/server"
	"github.com/razorpay/slashdocs/api/internal/systemone"
	"github.com/razorpay/slashdocs/internal/render"
)

// awsKey is built from parts, so that this file does not look like it holds
// a secret.
var awsKey = "AKIA" + "IOSFODNN7EXAMPLE"

// keywordModel is a decision model that says yes to the incident question
// for a text with "breach", and to the secrets question for a text with
// "password". It fails for a text with "unavailable".
func keywordModel(t *testing.T) server.Option {
	t.Helper()
	yes := func(state, word string) float64 {
		if strings.Contains(state, word) {
			return 0.95
		}
		return 0.05
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			State string `json:"state"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || strings.Contains(in.State, "unavailable") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{
			"incident": map[string]any{"noul": yes(in.State, "breach")},
			"secrets":  map[string]any{"noul": yes(in.State, "password")},
		}})
	}))
	t.Cleanup(srv.Close)
	model, err := systemone.New(systemone.Config{URL: srv.URL + "/v1/systemone", APIKey: "key", Models: []string{"mash-s1-dot1"}, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	checker, err := safety.New(safety.Config{
		Model:                model,
		IncidentInstructions: safety.DefaultIncidentInstructions, SecretsInstructions: safety.DefaultSecretsInstructions,
		Threshold: 0.8, Timeout: time.Second, MaxParts: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	return server.WithSafetyCheck(checker)
}

// sharingEnv shares each new document with everyone by default.
func sharingEnv(t *testing.T, options ...server.Option) *testEnv {
	return newConfiguredTestEnv(t, server.Config{Environment: "test", Deployment: "org", OrgName: "Acme", DefaultDocPermission: repo.RoleViewer}, options...)
}

func createHTML(t *testing.T, e *testEnv, html string, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	fields["title"] = "Checked"
	body, contentType := multipartBody(t, fields, "file", "doc.html", html)
	return doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{
		"Content-Type":     contentType,
		"X-Test-Principal": principalHeader(fixtureUser),
	})
}

type checkedResponse struct {
	ID           string          `json:"id"`
	DefaultGrant json.RawMessage `json:"default_grant"`
	Notice       *struct {
		Message string `json:"message"`
		Private bool   `json:"private"`
	} `json:"security_notice"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details struct {
			Findings []struct {
				Kind string `json:"kind"`
				Line int    `json:"line"`
			} `json:"findings"`
		} `json:"details"`
	} `json:"error"`
}

func decodeChecked(t *testing.T, rr *httptest.ResponseRecorder, status int) checkedResponse {
	t.Helper()
	assertStatus(t, rr, status)
	if strings.Contains(rr.Body.String(), awsKey) {
		t.Fatalf("the response shows the secret: %s", rr.Body.String())
	}
	var out checkedResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCreateRefusesSecretsUnlessAllowed(t *testing.T) {
	e := sharingEnv(t)
	html := "<html><body>\n<p>" + awsKey + "</p></body></html>"

	refused := decodeChecked(t, createHTML(t, e, html, map[string]string{}), http.StatusUnprocessableEntity)
	if refused.Error.Code != "secrets_detected" || len(refused.Error.Details.Findings) != 1 || refused.Error.Details.Findings[0].Line != 2 {
		t.Fatalf("refusal = %+v", refused.Error)
	}
	decodeChecked(t, createHTML(t, e, html, map[string]string{"allow_secrets": "true"}), http.StatusCreated)
}

func TestCreateRefusesAModelSecretUnlessAllowed(t *testing.T) {
	e := sharingEnv(t, keywordModel(t))
	html := "<p>The database password is in the next line.</p>"

	refused := decodeChecked(t, createHTML(t, e, html, map[string]string{}), http.StatusUnprocessableEntity)
	if refused.Error.Code != "secrets_detected" || len(refused.Error.Details.Findings) != 1 || refused.Error.Details.Findings[0].Line != 0 {
		t.Fatalf("refusal = %+v, want one finding with no line", refused.Error)
	}
	decodeChecked(t, createHTML(t, e, html, map[string]string{"allow_secrets": "true"}), http.StatusCreated)
}

func TestCreateKeepsAnIncidentPrivate(t *testing.T) {
	for _, tc := range []struct {
		name        string
		text        string
		wantPrivate bool
	}{
		{"incident", "We found a breach in prod.", true},
		{"not an incident", "The lunch menu.", false},
		{"model fails", "The model is unavailable.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := sharingEnv(t, keywordModel(t))
			out := decodeChecked(t, createHTML(t, e, "<p>"+tc.text+"</p>", map[string]string{}), http.StatusCreated)
			if private := out.DefaultGrant == nil; private != tc.wantPrivate {
				t.Fatalf("private = %v, want %v", private, tc.wantPrivate)
			}
			if (out.Notice != nil) != tc.wantPrivate || (out.Notice != nil && !out.Notice.Private) {
				t.Fatalf("security_notice = %+v", out.Notice)
			}
		})
	}
}

func TestCreateIncidentInASharedFolderOnlyWarns(t *testing.T) {
	e := sharingEnv(t, keywordModel(t))
	ctx := context.Background()
	folder, err := e.store.CreateFolder(ctx, fixtureUser, "Shared", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.CreateGrant(ctx, "folder", folder.ID, auth.Principal{Type: auth.PrincipalAnyone}, repo.RoleViewer, fixtureUser); err != nil {
		t.Fatal(err)
	}
	out := decodeChecked(t, createHTML(t, e, "<p>Postmortem of the breach.</p>", map[string]string{"folder_id": folder.ID}), http.StatusCreated)
	if out.Notice == nil || out.Notice.Private || !strings.Contains(out.Notice.Message, "folder") {
		t.Fatalf("security_notice = %+v, want a folder warning", out.Notice)
	}
}

func TestVersionUploadChecks(t *testing.T) {
	e := sharingEnv(t, keywordModel(t))
	// The store takes the document as it is: the owner kept the secrets.
	kept := "<p>" + awsKey + "</p><p>The password is hunter2.</p>"
	d, v, err := e.store.CreateDocument(context.Background(), fixtureOwner, "Doc", "", render.HTML, []byte(kept))
	if err != nil {
		t.Fatal(err)
	}
	docID, verID := d.ID, v.ID

	// Secrets that the base has do not count again, for the regex and for
	// the model.
	warned := decodeChecked(t, push(t, e, docID, verID, kept+"<p>Postmortem of the breach.</p>", fixtureOwner), http.StatusCreated)
	if warned.Notice == nil || warned.Notice.Private {
		t.Fatalf("security_notice = %+v, want a warning that changes no access", warned.Notice)
	}
	var latest struct {
		CurrentVersionID string `json:"current_version_id"`
	}
	if err := json.Unmarshal(do(t, e.h, http.MethodGet, "/v1/documents/"+docID, "", map[string]string{"X-Test-Principal": principalHeader(fixtureOwner)}).Body.Bytes(), &latest); err != nil {
		t.Fatal(err)
	}

	for name, added := range map[string]string{
		"regex": kept + "<p>" + "rzp_live_" + "AbCdEfGh123456</p>",
		"model": kept + "<p>The root password is swordfish.</p>",
	} {
		refused := decodeChecked(t, push(t, e, docID, latest.CurrentVersionID, added, fixtureOwner), http.StatusUnprocessableEntity)
		if refused.Error.Code != "secrets_detected" || len(refused.Error.Details.Findings) != 1 {
			t.Fatalf("%s: refusal = %+v", name, refused.Error)
		}
	}
	decodeChecked(t, pushWith(t, e, docID, map[string]string{"base_version_id": latest.CurrentVersionID, "allow_secrets": "true"}, kept+"<p>The root password is swordfish.</p>", fixtureOwner), http.StatusCreated)
}

func TestEditRefusesSecretsUnlessAllowed(t *testing.T) {
	e := newTestEnv(t)
	docID, _ := createEditableDocument(t, e)
	edit := map[string]any{"edits": []map[string]string{{"old_string": "10 minutes", "new_string": awsKey}}}

	status, body := postEdits(t, e, docID, fixtureEditor, edit)
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(body), "secrets_detected") || strings.Contains(string(body), awsKey) {
		t.Fatalf("edit = %d %s, want 422 secrets_detected", status, body)
	}
	edit["allow_secrets"] = true
	if status, body := postEdits(t, e, docID, fixtureEditor, edit); status != http.StatusCreated {
		t.Fatalf("edit with allow_secrets = %d %s", status, body)
	}
}

func TestEditAsksAboutTheNewText(t *testing.T) {
	e := newConfiguredTestEnv(t, server.Config{Environment: "test"}, keywordModel(t))
	docID, _ := createEditableDocument(t, e)

	status, body := postEdits(t, e, docID, fixtureEditor, map[string]any{"edits": []map[string]string{{"old_string": "10 minutes", "new_string": "the password"}}})
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(body), "secrets_detected") {
		t.Fatalf("edit = %d %s, want 422 secrets_detected", status, body)
	}
	status, body = postEdits(t, e, docID, fixtureEditor, map[string]any{"edits": []map[string]string{{"old_string": "10 minutes", "new_string": "the breach"}}})
	if status != http.StatusCreated || !strings.Contains(string(body), "security_notice") {
		t.Fatalf("edit = %d %s, want 201 with a security_notice", status, body)
	}
}
