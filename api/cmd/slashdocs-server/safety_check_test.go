package main

import (
	"strings"
	"testing"
)

func TestLoadSafetyCheck(t *testing.T) {
	const url, key = "SLASHDOCS_SYSTEM_ONE_URL", "SLASHDOCS_SYSTEM_ONE_API_KEY"
	for _, tc := range []struct {
		name    string
		env     map[string]string
		wantOn  bool
		wantErr string
	}{
		{"off without System One", map[string]string{}, false, ""},
		{"on with a URL and a key", map[string]string{url: "https://model.example/v1/systemone", key: "key"}, true, ""},
		{"a URL needs a key", map[string]string{url: "https://model.example/v1/systemone"}, false, "API key"},
		{"a URL must be https", map[string]string{url: "http://model.example/v1/systemone", key: "key"}, false, "https"},
		{"a bad threshold", map[string]string{url: "https://model.example/v1/systemone", key: "key", "SLASHDOCS_SAFETY_CHECK_THRESHOLD": "high"}, false, "THRESHOLD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{
				url, key, "SLASHDOCS_SYSTEM_ONE_PRIMARY_MODEL", "SLASHDOCS_SYSTEM_ONE_SECONDARY_MODEL", "SLASHDOCS_SAFETY_CHECK_THRESHOLD", "SLASHDOCS_SAFETY_CHECK_INCIDENT_INSTRUCTIONS",
				"SLASHDOCS_SAFETY_CHECK_SECRETS_INSTRUCTIONS", "SLASHDOCS_SAFETY_CHECK_TIMEOUT", "SLASHDOCS_SAFETY_CHECK_MAX_PARTS",
			} {
				t.Setenv(name, tc.env[name])
			}
			option, err := loadSafetyCheck()
			if (option != nil) != tc.wantOn || (tc.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("loadSafetyCheck = (%v, %v), want on %v and an error with %q", option != nil, err, tc.wantOn, tc.wantErr)
			}
		})
	}
}
