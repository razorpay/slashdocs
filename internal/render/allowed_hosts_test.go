package render

import (
	"errors"
	"strings"
	"testing"
)

func TestAllowedHostsCSPWithoutHostsKeepsDefault(t *testing.T) {
	if got, want := AllowedHostsCSP("https://app.example", nil), CSP("https://app.example"); got != want {
		t.Fatalf("AllowedHostsCSP(nil) = %q, want %q", got, want)
	}
	if got := PrintCSP(nil); !strings.Contains(got, "connect-src *") || !strings.Contains(got, "frame-ancestors 'none'") {
		t.Fatalf("PrintCSP(nil) = %q, want the unrestricted print policy", got)
	}
}

func TestAllowedHostsCSPLimitsEverySourceDirective(t *testing.T) {
	csp := AllowedHostsCSP("https://app.example", []string{"fonts.googleapis.com", "*.example.net"})
	src := "'self' https://fonts.googleapis.com https://*.example.net"
	for _, want := range []string{
		"default-src 'none'",
		"img-src " + src + " data: blob:",
		"media-src " + src + " data: blob:",
		"font-src " + src + " data:",
		"style-src " + src + " 'unsafe-inline'",
		"script-src " + src + " 'unsafe-inline' 'unsafe-eval'",
		"connect-src " + src,
		"frame-src " + src,
		"worker-src " + src + " blob:",
		"form-action 'none'",
		"object-src 'none'",
		"frame-ancestors https://app.example",
	} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP = %q, want %q", csp, want)
		}
	}
	if strings.Contains(strings.ReplaceAll(csp, "https://*.", ""), "*") {
		t.Fatalf("CSP = %q, want no wildcard sources", csp)
	}
	if printCSP := PrintCSP([]string{"fonts.googleapis.com"}); !strings.Contains(printCSP, "connect-src 'self' https://fonts.googleapis.com") || !strings.Contains(printCSP, "frame-ancestors 'none'") {
		t.Fatalf("PrintCSP = %q", printCSP)
	}
}

func TestParseAllowedHosts(t *testing.T) {
	got, err := ParseAllowedHosts([]string{" Fonts.GoogleAPIs.com ", "", "*.example.net", "cdn.jsdelivr.net"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "fonts.googleapis.com,*.example.net,cdn.jsdelivr.net"; strings.Join(got, ",") != want {
		t.Fatalf("ParseAllowedHosts = %v, want %s", got, want)
	}
	for _, bad := range []string{
		"https://fonts.googleapis.com",
		"fonts.googleapis.com/css",
		"fonts.googleapis.com:443",
		"localhost",
		"*",
		"a.*.example.com",
		"evil.com; script-src *",
		"evil.com 'unsafe-inline'",
		"-bad.example.com",
	} {
		if _, err := ParseAllowedHosts([]string{bad}); !errors.Is(err, ErrInvalidAllowedHost) {
			t.Fatalf("ParseAllowedHosts(%q) error = %v, want ErrInvalidAllowedHost", bad, err)
		}
	}
}
