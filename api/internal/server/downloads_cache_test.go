package server

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"
	"testing/fstest"
)

func TestCLIAssetsReuseCachedMetadata(t *testing.T) {
	assets := currentCLI().assets
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if &currentCLI().assets[0] != &assets[0] {
				t.Error("asset metadata was copied or recomputed")
			}
		})
	}
	wg.Wait()
}

func TestNewCLIReleaseReadsBinariesAndSignatures(t *testing.T) {
	files := fstest.MapFS{
		"signing-public-key":         {Data: []byte("new-key\n")},
		"slashdocs-linux-amd64":      {Data: []byte("binary")},
		"slashdocs-linux-amd64.sig":  {Data: []byte("signature")},
		"slashdocs-darwin-arm64.sig": {Data: []byte("signature of a missing binary")},
	}
	r := newCLIRelease(files, "/cli/bridge", "v1.2.3", "")

	if r.signer != "new-key" || r.version != "v1.2.3" {
		t.Fatalf("release = (%q, %q), want (new-key, v1.2.3)", r.signer, r.version)
	}
	sum := sha256.Sum256([]byte("binary"))
	for _, a := range r.assets {
		if a.URL != "/cli/bridge/"+a.OS+"/"+a.Arch {
			t.Errorf("URL = %q", a.URL)
		}
		if a.OS == "linux" && a.Arch == "amd64" {
			if a.SHA256 != hex.EncodeToString(sum[:]) || a.Size != 6 || string(a.Signature) != "signature" {
				t.Errorf("linux/amd64 asset = %+v", a)
			}
		} else if a.Size != 0 || a.SHA256 != "" {
			t.Errorf("%s/%s has metadata but no binary: %+v", a.OS, a.Arch, a)
		}
	}
}

func TestOfferedCLIGivesTheBridgeToCLIsThatDoNotTrustTheCurrentKey(t *testing.T) {
	current := cliRelease{version: "v2.0.0", signer: "new"}
	bridge := cliRelease{version: "v1.5.0"}
	for _, tc := range []struct {
		name, trusted   string
		current, bridge cliRelease
		want            string
	}{
		{"CLI from before the bridge", "", current, bridge, "v1.5.0"},
		{"CLI that trusts only the old key", "old", current, bridge, "v1.5.0"},
		{"bridge CLI", "old,new", current, bridge, "v2.0.0"},
		{"CLI after the bridge", "new", current, bridge, "v2.0.0"},
		{"server with no bridge", "old", current, cliRelease{}, "v2.0.0"},
		{"server with unsigned binaries", "old", cliRelease{version: "v2.0.0"}, bridge, "v2.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := offeredCLI(tc.trusted, tc.current, tc.bridge).version; got != tc.want {
				t.Fatalf("offered %s, want %s", got, tc.want)
			}
		})
	}
}
