package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/razorpay/slashdocs/api/internal/server"
)

// createSource uploads a source in a file of the name, with the format
// field when it is set, and returns the ids of the document and its version.
func createSource(t *testing.T, e *testEnv, name, format, source string) (docID, verID string) {
	t.Helper()
	fields := map[string]string{"title": name}
	if format != "" {
		fields["format"] = format
	}
	body, contentType := multipartBody(t, fields, "file", name, source)
	rr := doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{
		"Content-Type":     contentType,
		"X-Test-Principal": principalHeader(fixtureOwner),
	})
	assertStatus(t, rr, http.StatusCreated)
	return jsonField(t, rr.Body.Bytes(), "id"), jsonField(t, rr.Body.Bytes(), "current_version_id")
}

func TestMarkdownDocumentKeepsItsSourceAndRendersAPage(t *testing.T) {
	e := newConfiguredTestEnv(t, server.Config{Environment: "test", AppOrigin: "https://app.example", SessionSecret: "test-secret"})
	const source = "# Launch plan\n\nShip **it** on Monday.\n"
	docID, verID := createSource(t, e, "plan.md", "", source)
	owner := map[string]string{"X-Test-Principal": principalHeader(fixtureOwner)}

	doc := do(t, e.h, http.MethodGet, "/v1/documents/"+docID, "", owner)
	if got := jsonField(t, doc.Body.Bytes(), "format"); got != "markdown" {
		t.Fatalf("format = %q, want markdown", got)
	}

	raw := do(t, e.h, http.MethodGet, "/v1/documents/"+docID+"/versions/"+verID+"/html", "", owner)
	assertStatus(t, raw, http.StatusOK)
	if raw.Body.String() != source || !strings.Contains(raw.Header().Get("Content-Disposition"), ".md\"") ||
		!strings.HasPrefix(raw.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("source = %q, headers = %v, want the Markdown as a .md file", raw.Body.String(), raw.Header())
	}

	tok := do(t, e.h, http.MethodPost, "/v1/documents/"+docID+"/versions/"+verID+"/render-token", "", owner)
	rendered := do(t, e.h, http.MethodGet, "/v/"+docID+"/"+verID+"?token="+jsonField(t, tok.Body.Bytes(), "token"), "", nil)
	assertStatus(t, rendered, http.StatusOK)
	if !strings.Contains(rendered.Body.String(), "id=&#34;launch-plan&#34;&gt;Launch plan&lt;/h1&gt;") {
		t.Fatalf("render = %q, want the page of the Markdown", rendered.Body.String())
	}

	headings := do(t, e.h, http.MethodGet, "/v1/documents/"+docID+"/headings", "", owner)
	if !strings.Contains(headings.Body.String(), `"id":"launch-plan"`) {
		t.Fatalf("headings = %s, want the heading of the page", headings.Body.String())
	}

	// The comment quotes the page, which has no ** around "it".
	assertStatus(t, do(t, e.h, http.MethodPost, "/v1/documents/"+docID+"/comments", fmt.Sprintf(`{
	  "version_id": %q, "body": "Which Monday?",
	  "anchor": { "quote": "Ship it on Monday", "prefix": "", "suffix": "" }
	}`, verID), map[string]string{"Content-Type": "application/json", "X-Test-Principal": principalHeader(fixtureOwner)}), http.StatusCreated)
	comments := do(t, e.h, http.MethodGet, "/v1/documents/"+docID+"/comments", "", owner)
	var list struct {
		Items []struct {
			Placement struct {
				Status string `json:"status"`
			} `json:"current_placement"`
		} `json:"items"`
	}
	if err := json.Unmarshal(comments.Body.Bytes(), &list); err != nil || len(list.Items) != 1 || list.Items[0].Placement.Status != "attached" {
		t.Fatalf("comments = %s, want the comment attached to the page", comments.Body.String())
	}
}

func TestCreateDocumentFormat(t *testing.T) {
	e := newTestEnv(t)
	owner := map[string]string{"X-Test-Principal": principalHeader(fixtureOwner)}
	for _, c := range []struct{ name, format, want string }{
		{"report.html", "", "html"},
		{"stdin", "", "html"},
		{"data.csv", "", "csv"},
		{"main.py", "", "python"},
		{"document.html", "md", "markdown"},
	} {
		docID, _ := createSource(t, e, c.name, c.format, "x")
		doc := do(t, e.h, http.MethodGet, "/v1/documents/"+docID, "", owner)
		if got := jsonField(t, doc.Body.Bytes(), "format"); got != c.want {
			t.Errorf("%s with format %q: format = %q, want %q", c.name, c.format, got, c.want)
		}
	}

	body, contentType := multipartBody(t, map[string]string{"title": "x", "format": "docx"}, "file", "x.docx", "x")
	assertStatus(t, doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{
		"Content-Type": contentType, "X-Test-Principal": principalHeader(fixtureOwner),
	}), http.StatusBadRequest)
}

func TestNewVersionKeepsTheFormatOfTheDocument(t *testing.T) {
	e := newTestEnv(t)
	docID, verID := createSource(t, e, "plan.md", "", "# Plan\n")
	for _, c := range []struct {
		name string
		want int
	}{
		{"data.csv", http.StatusBadRequest},
		{"plan.html", http.StatusBadRequest},
		{"plan.md", http.StatusCreated},
		{"stdin", http.StatusCreated},
		{"document", http.StatusCreated},
	} {
		body, contentType := multipartBody(t, map[string]string{"base_version_id": verID}, "file", c.name, "# Plan "+c.name+"\n")
		rr := doRaw(t, e.h, http.MethodPost, "/v1/documents/"+docID+"/versions", body, map[string]string{
			"Content-Type":     contentType,
			"X-Test-Principal": principalHeader(fixtureOwner),
		})
		if rr.Code != c.want {
			t.Errorf("push of %s: status %d, want %d: %s", c.name, rr.Code, c.want, rr.Body.String())
		}
		if rr.Code == http.StatusCreated {
			verID = jsonField(t, rr.Body.Bytes(), "id")
		}
	}
}

func TestNewVersionOfCodeTakesAnyCode(t *testing.T) {
	e := newTestEnv(t)
	// .sql reads as mysql, and .txt as text: both make the listing of sql.
	docID, verID := createSource(t, e, "query", "sql", "select 1;\n")
	for _, name := range []string{"query.sql", "query.txt"} {
		body, contentType := multipartBody(t, map[string]string{"base_version_id": verID}, "file", name, "select 2; -- "+name+"\n")
		rr := doRaw(t, e.h, http.MethodPost, "/v1/documents/"+docID+"/versions", body, map[string]string{
			"Content-Type":     contentType,
			"X-Test-Principal": principalHeader(fixtureOwner),
		})
		assertStatus(t, rr, http.StatusCreated)
		verID = jsonField(t, rr.Body.Bytes(), "id")
	}
}
