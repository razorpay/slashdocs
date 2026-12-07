package server

import "testing"

func TestMCPRedirectTarget(t *testing.T) {
	for _, tc := range []struct{ uri, want string }{
		{"https://client.example:8443/callback", "client.example:8443"},
		{"https://Client.Example:443/callback", "client.example"},
		{"https://аpple.com/callback", "xn--pple-43d.com"},
		{"http://[::1]:5678/callback", "http://[::1]:5678"},
		{"cursor://client.example/callback", "cursor://"},
		{"Cursor:/https://apple.com/callback", "cursor://"},
	} {
		if got := mcpRedirectTarget(tc.uri); got != tc.want {
			t.Errorf("mcpRedirectTarget(%q) = %q, want %q", tc.uri, got, tc.want)
		}
	}
}

func TestMCPRequestLimitPreservesHTMLEscapingHeadroom(t *testing.T) {
	// A JSON encoder may represent one input byte as a six-byte escape. Leave
	// another MiB for the JSON-RPC request and tool argument envelope.
	const minimum = int64(maxHTMLBytes*6 + (1 << 20))
	if maxMCPRequestBytes < minimum {
		t.Fatalf("MCP request limit = %d, want at least %d for a maximally escaped HTML payload", maxMCPRequestBytes, minimum)
	}
}
