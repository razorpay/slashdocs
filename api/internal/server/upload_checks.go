package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/razorpay/slashdocs/api/internal/safety"
	"github.com/razorpay/slashdocs/internal/secretscan"
	"github.com/razorpay/slashdocs/internal/textedit"
)

// WithSafetyCheck asks checker whether each write describes a security
// incident or holds a secret.
func WithSafetyCheck(checker *safety.Checker) Option {
	return func(d *dependencies) { d.safety = checker }
}

// allowSecretsField is the form field with which a caller keeps the secrets
// that the server finds in an upload.
const allowSecretsField = "allow_secrets"

// secretsError refuses a write that adds secrets. It names each secret by
// kind and line, and never holds the secret.
type secretsError struct{ findings []secretscan.Finding }

func (e *secretsError) Error() string {
	return "the document has secrets: " + secretscan.Describe(e.findings) +
		". Remove them, or upload again with allow_secrets if they must stay."
}

// checkSecrets refuses doc when it has secrets that base does not have,
// unless the caller allowed them.
func checkSecrets(allowed bool, base, doc []byte) error {
	if allowed {
		return nil
	}
	if findings := secretscan.Scan(base, doc); len(findings) > 0 {
		return &secretsError{findings}
	}
	return nil
}

// secretsDetected answers a write that checkSecrets refused.
func secretsDetected(c *gin.Context, err *secretsError) {
	c.JSON(http.StatusUnprocessableEntity, errorResponse("secrets_detected", err.Error(), gin.H{"findings": err.findings}))
}

// securityNotice tells the writer that a document looks like a security
// incident. Private is set when the server kept a new document private.
type securityNotice struct {
	Message string `json:"message"`
	Private bool   `json:"private"`
}

// safetyVerdict is the answer of the decision model for one write.
type safetyVerdict struct {
	safety.Result
	err error
}

// checkSafety asks about the text that a write adds. It is nil when the
// check is off, and then does not call text.
func (h handlers) checkSafety(c *gin.Context, text func() string) *safetyVerdict {
	if h.deps.safety == nil {
		return nil
	}
	r, err := h.deps.safety.Check(c.Request.Context(), text())
	return &safetyVerdict{r, err}
}

// addedText is the text that html adds to its base version. When base is
// not a version of the document, it is all the text of html.
func (h handlers) addedText(c *gin.Context, docID, baseID string, html []byte) string {
	var base []byte
	if v, err := h.deps.repository.GetVersion(c.Request.Context(), baseID); err == nil && v.DocumentID == docID {
		base, _ = h.deps.repository.GetVersionHTML(c.Request.Context(), baseID)
	}
	return textedit.AddedText(base, html)
}

// isIncident is false when the check is off. A failed check never blocks or
// hides a document.
func (v *safetyVerdict) isIncident() bool { return v != nil && v.Incident }

// modelSecret is the finding of the decision model. The model does not say
// where the secret is.
var modelSecret = secretscan.Finding{Kind: "text that looks like a secret, such as a password or a token"}

// refuseSecrets refuses the write when the model found a secret, unless the
// caller allowed secrets.
func (v *safetyVerdict) refuseSecrets(allowed bool) error {
	if allowed || v == nil || !v.Secrets {
		return nil
	}
	return &secretsError{[]secretscan.Finding{modelSecret}}
}

// logSafety records the decision without the text of the document. The IDs
// are empty when the write was refused.
func (h handlers) logSafety(c *gin.Context, v *safetyVerdict, docID, versionID string) {
	if v == nil {
		return
	}
	attrs := []any{
		slog.String("document_id", docID), slog.String("version_id", versionID),
		slog.Any("models", v.Models), slog.Int("parts", v.Parts),
		slog.Bool("incident", v.Incident), slog.Float64("incident_probability", v.Highest.Incident),
		slog.Bool("secrets", v.Secrets), slog.Float64("secrets_probability", v.Highest.Secrets),
	}
	if v.err != nil {
		requestLogger(c).Warn("safety check failed", append(attrs, slog.Any("error", v.err))...)
		return
	}
	requestLogger(c).Info("safety check", attrs...)
}

// createNotice tells the writer of a new document that looks like an
// incident whether it stayed private. A folder that shares the document
// shares it whatever the server does with the document's own grants.
func createNotice(v *safetyVerdict, folderShares bool) *securityNotice {
	switch {
	case !v.isIncident():
		return nil
	case folderShares:
		return &securityNotice{Message: "This document looks like a security incident, and its folder shares it with other people. Check who has access, and share access carefully."}
	default:
		return &securityNotice{Message: "This document looks like a security incident, so it is private. Share access carefully.", Private: true}
	}
}

// versionNotice warns the writer of a version that looks like an incident.
// Access does not change after a document is created.
func versionNotice(v *safetyVerdict) *securityNotice {
	if !v.isIncident() {
		return nil
	}
	return &securityNotice{Message: "This version looks like a security incident. Check who has access to the document, and share access carefully."}
}

// asSecretsError reports whether err refused a write for its secrets.
func asSecretsError(err error) (*secretsError, bool) {
	var s *secretsError
	return s, errors.As(err, &s)
}
