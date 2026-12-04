package cli

// Version, Commit, and SigningPublicKey are set with -ldflags in release
// builds. SigningPublicKey is a comma-separated list of the base64 ed25519
// public keys that examine the signatures of CLI releases. A build without it
// installs no updates. See docs/releasing.md.
var (
	Version          = "dev"
	Commit           = ""
	SigningPublicKey = ""
)
