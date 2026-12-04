package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/repo"
	"github.com/razorpay/slashdocs/api/internal/server"
)

// createDocumentWithFields uploads a document with extra multipart form
// fields and returns the raw response for default_permission assertions.
func createDocumentWithFields(t *testing.T, e *testEnv, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	if _, ok := fields["title"]; !ok {
		fields["title"] = "Default sharing"
	}
	body, contentType := multipartBody(t, fields, "file", "doc.html", "<html><body>x</body></html>")
	return doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{
		"Content-Type":     contentType,
		"X-Test-Principal": principalHeader(fixtureUser),
	})
}

// decodeDefaultGrant parses a 201 create response into id plus the optional
// default_grant payload (nil when the document stayed private).
func decodeDefaultGrant(t *testing.T, body []byte) (docID string, grant *struct {
	GrantID   string `json:"grant_id"`
	Principal struct {
		Type string `json:"type"`
	} `json:"principal"`
	Role string `json:"role"`
}) {
	t.Helper()
	var out struct {
		ID           string `json:"id"`
		DefaultGrant *struct {
			GrantID   string `json:"grant_id"`
			Principal struct {
				Type string `json:"type"`
			} `json:"principal"`
			Role string `json:"role"`
		} `json:"default_grant"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("bad create document response: %v", err)
	}
	return out.ID, out.DefaultGrant
}

func TestCreateDocument(t *testing.T) {
	e := newTestEnv(t)
	body, contentType := multipartBody(t, map[string]string{
		"title": "Q3 business review",
	}, "file", "review.html", "<html><body>Hello</body></html>")

	rr := doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{
		"Content-Type":     contentType,
		"X-Test-Principal": principalHeader(fixtureUser),
	})

	assertStatus(t, rr, http.StatusCreated)
	docID := jsonField(t, rr.Body.Bytes(), "id")
	verID := jsonField(t, rr.Body.Bytes(), "current_version_id")
	if !strings.HasPrefix(docID, "doc_") || !strings.HasPrefix(verID, "ver_") {
		t.Fatalf("created ids = %q / %q, want doc_/ver_ prefixes", docID, verID)
	}

	got := do(t, e.h, http.MethodGet, "/v1/documents/"+docID, "", map[string]string{
		"X-Test-Principal": principalHeader(fixtureUser),
	})
	assertStatus(t, got, http.StatusOK)
	if jsonField(t, got.Body.Bytes(), "title") != "Q3 business review" {
		t.Fatalf("document round-trip lost title: %s", got.Body.String())
	}
	if jsonField(t, got.Body.Bytes(), "current_version_id") != verID {
		t.Fatalf("document round-trip lost version: %s", got.Body.String())
	}
}

func TestCreateDocumentInFolder(t *testing.T) {
	e := newTestEnv(t)
	owner := principalHeader(fixtureOwner)
	folderID := createFolder(t, e, `{"title":"Engineering"}`, owner)
	create := func(title, folderID, principal string) *httptest.ResponseRecorder {
		t.Helper()
		body, contentType := multipartBody(t, map[string]string{"title": title, "folder_id": folderID}, "file", "doc.html", "<html><body>text</body></html>")
		return doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{"Content-Type": contentType, "X-Test-Principal": principal})
	}
	folderDocuments := func() string {
		t.Helper()
		rr := do(t, e.h, http.MethodGet, "/v1/folders/"+folderID+"/documents", "", map[string]string{"X-Test-Principal": owner})
		assertStatus(t, rr, http.StatusOK)
		return rr.Body.String()
	}

	rr := create("Spec", folderID, owner)
	assertStatus(t, rr, http.StatusCreated)
	if got := jsonField(t, rr.Body.Bytes(), "folder_id"); got != folderID {
		t.Fatalf("folder_id = %q, want %q", got, folderID)
	}
	if strings.Contains(rr.Body.String(), "permission_warning") {
		t.Fatalf("a private folder gave a warning: %s", rr.Body.String())
	}
	if docID := jsonField(t, rr.Body.Bytes(), "id"); !strings.Contains(folderDocuments(), docID) {
		t.Fatalf("folder documents do not have %s", docID)
	}
	if root := do(t, e.h, http.MethodGet, "/v1/documents", "", map[string]string{"X-Test-Principal": owner}); strings.Contains(root.Body.String(), "Spec") {
		t.Fatalf("the root has the document: %s", root.Body.String())
	}

	// A folder that the caller cannot edit (403), or that does not exist
	// (404), refuses the document before it exists.
	assertStatus(t, create("Refused", folderID, principalHeader(fixtureStranger)), http.StatusForbidden)
	assertStatus(t, create("Refused", "fld_missing", owner), http.StatusNotFound)
	if strings.Contains(folderDocuments(), "Refused") {
		t.Fatal("a refused create made a document")
	}

	rr = do(t, e.h, http.MethodPost, "/v1/folders/"+folderID+"/grants", `{"address":"`+fixtureStranger.Email+`","role":"viewer"}`,
		map[string]string{"X-Test-Principal": owner, "Content-Type": "application/json"})
	assertStatus(t, rr, http.StatusCreated)
	rr = create("Shared spec", folderID, owner)
	assertStatus(t, rr, http.StatusCreated)
	if !strings.Contains(rr.Body.String(), `"kind":"may_broaden_access"`) {
		t.Fatalf("a shared folder gave no warning: %s", rr.Body.String())
	}
}

func TestDocumentSearchPrimitives(t *testing.T) {
	e := newTestEnv(t)
	headers := map[string]string{
		"Content-Type":     "application/json",
		"X-Test-Principal": principalHeader(fixtureOwner),
	}
	rr := do(t, e.h, http.MethodPut, "/v1/documents/"+e.doc.ID+"/labels", `{"labels":["api-review","payments"]}`, headers)
	assertStatus(t, rr, http.StatusOK)

	search := func(query string) string {
		t.Helper()
		rr := do(t, e.h, http.MethodGet, "/v1/documents?"+query, "", headers)
		assertStatus(t, rr, http.StatusOK)
		return rr.Body.String()
	}
	for _, query := range []string{
		`fix from:me label:api-review,payments`,
		`FIXTURE from:@owner -draft`,
		`"fixture" from:owner@example.com on:today`,
		`during:` + time.Now().UTC().Format("2006-01") + ` after:2000-01-01`,
		`fixture from:someone-else from:owner`,
		// A partly typed modifier has no effect.
		`fixture before: on:2026-0`,
	} {
		if body := search("q=" + url.QueryEscape(query)); !strings.Contains(body, e.doc.ID) {
			t.Errorf("search %q did not return the document: %s", query, body)
		}
	}
	for _, query := range []string{
		`fixture -fix`,
		`fixture from:someone-else`,
		`fixture before:today`,
		`fixture label:missing`,
		`"label:payments"`,
	} {
		if body := search("q=" + url.QueryEscape(query)); strings.Contains(body, e.doc.ID) {
			t.Errorf("search %q returned the document: %s", query, body)
		}
	}
	if body := search("tz=Asia/Kolkata&q=" + url.QueryEscape("fixture on:today")); !strings.Contains(body, e.doc.ID) {
		t.Errorf("search in a time zone did not return the document: %s", body)
	}

	// The legacy label parameter remains compatible and combines with q.
	if body := search("q=fixture&label=payments"); !strings.Contains(body, e.doc.ID) {
		t.Fatalf("legacy label compatibility search did not return document: %s", body)
	}

	rr = do(t, e.h, http.MethodGet, "/v1/documents?q=fixture&tz=Mars/Olympus", "", headers)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestDocumentListPages(t *testing.T) {
	e := newTestEnv(t)
	for _, title := range []string{"Paged one", "Paged two"} {
		e.createDocument(title, "<html><body>text</body></html>", fixtureOwner)
	}
	headers := map[string]string{"X-Test-Principal": principalHeader(fixtureOwner)}
	list := func(query string) (ids []string, more bool) {
		t.Helper()
		rr := do(t, e.h, http.MethodGet, "/v1/documents?"+query, "", headers)
		assertStatus(t, rr, http.StatusOK)
		var page struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			HasMore bool `json:"has_more"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		return ids, page.HasMore
	}

	// The list has the fixture document and the two above, and search finds
	// the two above.
	for _, tc := range []struct {
		query, next string
		limit       int
	}{
		{query: "limit=2", next: "limit=2&offset=2", limit: 2},
		{query: "q=paged&limit=1", next: "q=paged&limit=1&offset=1", limit: 1},
	} {
		first, more := list(tc.query)
		if len(first) != tc.limit || !more {
			t.Errorf("%s: %v, has_more %v, want a full page and more", tc.query, first, more)
		}
		second, more := list(tc.next)
		if len(second) != 1 || more || second[0] == first[0] {
			t.Errorf("%s: %v, has_more %v, want the last document only after %v", tc.next, second, more, first)
		}
	}
	if ids, more := list("limit=1000"); len(ids) != 3 || more {
		t.Errorf("limit above the maximum: %v, has_more %v, want all 3 documents", ids, more)
	}
	for _, query := range []string{"limit=0", "limit=x", "offset=-1", "offset=99999999999"} {
		assertStatus(t, do(t, e.h, http.MethodGet, "/v1/documents?"+query, "", headers), http.StatusBadRequest)
	}
}

func TestTemporarilyDisabledLabels(t *testing.T) {
	e := newConfiguredTestEnv(t, server.Config{
		Environment:   "test",
		DisableLabels: true,
	})
	headers := map[string]string{
		"Content-Type":     "application/json",
		"X-Test-Principal": principalHeader(fixtureOwner),
	}

	rr := do(t, e.h, http.MethodPut, "/v1/documents/"+e.doc.ID+"/labels", `{"labels":["payments"]}`, headers)
	assertStatus(t, rr, http.StatusNotFound)
	assertJSON(t, rr.Body.Bytes(), `{"error":{"code":"feature_disabled","message":"Document labels are temporarily disabled"}}`)

	rr = do(t, e.h, http.MethodGet, "/v1/documents?label=payments", "", map[string]string{
		"X-Test-Principal": principalHeader(fixtureOwner),
	})
	assertStatus(t, rr, http.StatusNotFound)
}

func TestServiceAccountCanCreateDocument(t *testing.T) {
	e := newTestEnv(t)
	body, contentType := multipartBody(t, map[string]string{"title": "Bot doc"}, "file", "bot.html", "<html></html>")
	rr := doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{
		"Content-Type":     contentType,
		"X-Test-Principal": "service_account:" + e.sa.ID,
	})

	assertStatus(t, rr, http.StatusCreated)
	docID := jsonField(t, rr.Body.Bytes(), "id")
	verID := jsonField(t, rr.Body.Bytes(), "current_version_id")
	if !strings.HasPrefix(docID, "doc_") || !strings.HasPrefix(verID, "ver_") {
		t.Fatalf("created ids = %q / %q, want doc_/ver_ prefixes", docID, verID)
	}
}

func TestUpload50MiBLimit(t *testing.T) {
	e := newTestEnv(t)
	for _, test := range []struct {
		name   string
		bytes  int
		status int
	}{
		{"at limit", 50 * 1024 * 1024, http.StatusCreated},
		{"one byte over", 50*1024*1024 + 1, http.StatusRequestEntityTooLarge},
	} {
		t.Run(test.name, func(t *testing.T) {
			html := "<html>" + strings.Repeat("x", test.bytes-len("<html></html>")) + "</html>"
			body, contentType := multipartBody(t, map[string]string{"title": "Upload boundary"}, "file", "large.html", html)
			rr := doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{
				"Content-Type":     contentType,
				"X-Test-Principal": principalHeader(fixtureUser),
			})
			assertStatus(t, rr, test.status)
		})
	}
}

func TestAnyoneGrantGivesStrangerAccess(t *testing.T) {
	e := newTestEnv(t)
	stranger := map[string]string{"X-Test-Principal": principalHeader(fixtureStranger)}

	// Before any "anyone" grant, a stranger cannot see the document.
	rr := do(t, e.h, http.MethodGet, "/v1/documents/"+e.doc.ID, "", stranger)
	assertStatus(t, rr, http.StatusForbidden)

	// Owner grants the whole-server audience commenter access.
	rr = do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/grants", `{
	  "principal": { "type": "anyone" },
	  "role": "commenter"
	}`, map[string]string{
		"Content-Type":     "application/json",
		"X-Test-Principal": principalHeader(fixtureOwner),
	})
	assertStatus(t, rr, http.StatusCreated)

	// Now the stranger can view the document and create a comment (commenter).
	rr = do(t, e.h, http.MethodGet, "/v1/documents/"+e.doc.ID, "", stranger)
	assertStatus(t, rr, http.StatusOK)
}

func TestServiceAccountWithoutGrantCannotReadDocument(t *testing.T) {
	e := newTestEnv(t)
	rr := do(t, e.h, http.MethodGet, "/v1/documents/"+e.doc.ID, "", map[string]string{
		"X-Test-Principal": "service_account:" + e.sa.ID,
	})

	assertStatus(t, rr, http.StatusForbidden)
}

// A server-wide default applies the "anyone" grant at create and reports it
// back with the persisted grant id.
func TestCreateDocumentAppliesServerDefaultPermission(t *testing.T) {
	e := newConfiguredTestEnv(t, server.Config{Environment: "test", Deployment: "org", OrgName: "Acme", DefaultDocPermission: repo.RoleViewer})
	rr := createDocumentWithFields(t, e, map[string]string{})
	assertStatus(t, rr, http.StatusCreated)
	docID, grant := decodeDefaultGrant(t, rr.Body.Bytes())
	if grant == nil {
		t.Fatalf("create response missing default_grant: %s", rr.Body.String())
		return
	}
	if !strings.HasPrefix(grant.GrantID, "gr_") || grant.Principal.Type != "anyone" || grant.Role != "viewer" {
		t.Fatalf("default_grant = %+v, want gr_ id / anyone / viewer", grant)
	}

	// The reported grant id is the persisted one.
	access := do(t, e.h, http.MethodGet, "/v1/documents/"+docID+"/access", "", map[string]string{
		"X-Test-Principal": principalHeader(fixtureUser),
	})
	assertStatus(t, access, http.StatusOK)
	if !strings.Contains(access.Body.String(), grant.GrantID) {
		t.Fatalf("listed grants do not include default grant %s: %s", grant.GrantID, access.Body.String())
	}
}

// The request field overrides the server default in both directions: a
// private-default server honors an editor override, and a sharing-default
// server honors a private override by applying no grant.
func TestCreateDocumentRequestOverridesServerDefault(t *testing.T) {
	private := newTestEnv(t)
	rr := createDocumentWithFields(t, private, map[string]string{"default_permission": "editor"})
	assertStatus(t, rr, http.StatusCreated)
	if _, grant := decodeDefaultGrant(t, rr.Body.Bytes()); grant == nil || grant.Role != "editor" {
		t.Fatalf("editor override on a private server got %+v, want editor grant", grant)
	}

	sharing := newConfiguredTestEnv(t, server.Config{Environment: "test", Deployment: "org", OrgName: "Acme", DefaultDocPermission: repo.RoleViewer})
	rr = createDocumentWithFields(t, sharing, map[string]string{"default_permission": "private"})
	assertStatus(t, rr, http.StatusCreated)
	docID, grant := decodeDefaultGrant(t, rr.Body.Bytes())
	if grant != nil {
		t.Fatalf("private override on a sharing server still granted %+v", grant)
	}
	if strings.Contains(rr.Body.String(), "default_grant") {
		t.Fatalf("private create response should omit default_grant: %s", rr.Body.String())
	}
	access := do(t, sharing.h, http.MethodGet, "/v1/documents/"+docID+"/access", "", map[string]string{
		"X-Test-Principal": principalHeader(fixtureUser),
	})
	assertStatus(t, access, http.StatusOK)
	if strings.Contains(access.Body.String(), `"anyone"`) {
		t.Fatalf("private override still created an anyone grant: %s", access.Body.String())
	}
}

// Only the server-wide env is org-gated; an explicit request override is
// honored even on a public deployment.
func TestCreateDocumentOverrideHonoredOnPublicDeployment(t *testing.T) {
	e := newConfiguredTestEnv(t, server.Config{Environment: "test", Deployment: "public"})
	rr := createDocumentWithFields(t, e, map[string]string{"default_permission": "viewer"})
	assertStatus(t, rr, http.StatusCreated)
	if _, grant := decodeDefaultGrant(t, rr.Body.Bytes()); grant == nil || grant.Role != "viewer" {
		t.Fatalf("viewer override on a public server got %+v, want viewer grant", grant)
	}
}

func TestCreateDocumentRejectsInvalidDefaultPermission(t *testing.T) {
	rr := createDocumentWithFields(t, newTestEnv(t), map[string]string{"default_permission": "everyone"})
	assertStatus(t, rr, http.StatusBadRequest)
	if !strings.Contains(rr.Body.String(), "default_permission must be viewer, commenter, editor or private") {
		t.Fatalf("400 body missing vocabulary message: %s", rr.Body.String())
	}
}

// failingGrantRepo makes CreateGrant fail so the create handler's partial
// state (document exists, promised default grant absent) is observable.
type failingGrantRepo struct {
	repo.Repository
}

func (failingGrantRepo) CreateGrant(context.Context, string, string, auth.Principal, repo.Role, auth.Principal) (repo.Grant, error) {
	return repo.Grant{}, errors.New("forced grant failure")
}

// TestCreateDocumentGrantFailureErrors locks in the spec's failure contract:
// when the default grant cannot be applied, the request errors instead of
// returning a document that is silently less shared than promised.
func TestCreateDocumentGrantFailureErrors(t *testing.T) {
	e := newConfiguredTestEnv(t,
		server.Config{Environment: "test", Deployment: "org", DefaultDocPermission: repo.RoleViewer},
	)
	e.h = server.New(
		server.Config{Environment: "test", Deployment: "org", DefaultDocPermission: repo.RoleViewer},
		server.WithRepository(failingGrantRepo{e.store}),
		server.WithAuthenticator(testPrincipalAuth{}),
	).Handler()
	rr := createDocumentWithFields(t, e, map[string]string{})
	assertStatus(t, rr, http.StatusInternalServerError)
	if strings.Contains(rr.Body.String(), "default_grant") {
		t.Fatalf("failed grant must not report a default_grant: %s", rr.Body.String())
	}
}

// longHTML returns an HTML page whose visible text is more than the search
// text limit, so the server cuts it.
func longHTML() string {
	return "<html><body><p>" + strings.Repeat("word ", 60_000) + "</p></body></html>"
}

// TestCreateDocumentReportsSearchTruncation locks in that a create whose
// search text the limit cuts says so, and that a short document does not.
func TestCreateDocumentReportsSearchTruncation(t *testing.T) {
	e := newTestEnv(t)
	create := func(html string) map[string]any {
		t.Helper()
		body, contentType := multipartBody(t, map[string]string{"title": "Long"}, "file", "doc.html", html)
		rr := doRaw(t, e.h, http.MethodPost, "/v1/documents", body, map[string]string{
			"Content-Type":     contentType,
			"X-Test-Principal": principalHeader(fixtureOwner),
		})
		assertStatus(t, rr, http.StatusCreated)
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("bad create response: %v", err)
		}
		return out
	}
	if got := create("<html><body><p>short</p></body></html>"); got["search_truncated"] != nil {
		t.Fatalf("short document reported search_truncated: %v", got)
	}
	if got := create(longHTML()); got["search_truncated"] != true {
		t.Fatalf("long document did not report search_truncated: %v", got)
	}
}
