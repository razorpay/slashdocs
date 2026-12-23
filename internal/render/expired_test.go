package render

import (
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
)

func TestExpiredCSPLetsOnlyTheScriptOfThePageRun(t *testing.T) {
	script := regexp.MustCompile(`<script>(.*)</script>`).FindSubmatch(Expired)
	if script == nil {
		t.Fatalf("Expired = %q, want one script", Expired)
	}
	sum := sha256.Sum256(script[1])
	want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if csp := ExpiredCSP("https://app.example"); !strings.Contains(csp, want) {
		t.Fatalf("ExpiredCSP = %q, want %q", csp, want)
	}
}
