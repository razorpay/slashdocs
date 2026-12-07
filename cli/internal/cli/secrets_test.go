package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// cliAWSKey is built from parts, so that this file does not look like it
// holds a secret.
var cliAWSKey = "AKIA" + "IOSFODNN7EXAMPLE"

func TestCreateStopsASecretBeforeTheUpload(t *testing.T) {
	jsonTestEnv(t, failOnRequest(t))
	file := filepath.Join(t.TempDir(), "keys.html")
	writeTestFile(t, file, []byte("<p>intro</p>\n<p>"+cliAWSKey+"</p>"))

	_, err := Execute([]string{"docs", "create", file})
	if err == nil || !strings.Contains(err.Error(), "AWS access key on line 2") || !strings.Contains(err.Error(), "--force") || strings.Contains(err.Error(), cliAWSKey) {
		t.Fatalf("err = %v, want the kind, the line and --force, without the key", err)
	}
}

func TestCreateWithForceSendsTheOverrideAndShowsTheNotice(t *testing.T) {
	var allowed string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/documents" {
			http.NotFound(w, r)
			return
		}
		allowed = r.FormValue("allow_secrets")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "doc_1", "current_version_id": "ver_1",
			"security_notice": map[string]any{"message": "This document looks like a security incident, so it is private. Share access carefully.", "private": true},
		})
	}))
	t.Cleanup(srv.Close)
	jsonTestEnv(t, srv)
	file := filepath.Join(t.TempDir(), "keys.html")
	writeTestFile(t, file, []byte("<p>"+cliAWSKey+"</p>"))

	out, err := Execute([]string{"docs", "create", file, "--force"})
	if err != nil || allowed != "true" || !strings.Contains(out, "Warning: This document looks like a security incident") || strings.Contains(out, "org-wide") {
		t.Fatalf("err %v, allow_secrets %q, output %q", err, allowed, out)
	}
}

func TestServerRefusalOfSecretsNamesForce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code":    "secrets_detected",
			"message": "the document has secrets: private key on line 4.",
			"details": map[string]any{"findings": []map[string]any{{"kind": "private key", "line": 4}}},
		}})
	}))
	t.Cleanup(srv.Close)
	jsonTestEnv(t, srv)

	_, err := Execute([]string{"docs", "edit", "doc_1", "--old", "a", "--new", "b"})
	if err == nil || !strings.Contains(err.Error(), "private key on line 4") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v, want the finding and --force", err)
	}
}
