package cli

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/razorpay/slashdocs/internal/secretscan"
)

// forceHelp describes --force on the commands that write a document.
const forceHelp = "write the document even when it has secrets, such as API keys"

// refuseSecrets stops the upload of data before it is sent when data has
// secrets, unless the person passed --force. The server makes the same check
// for every client.
func refuseSecrets(data []byte, force bool) error {
	if force {
		return nil
	}
	if findings := secretscan.Scan(nil, data); len(findings) > 0 {
		return secretsFound(findings)
	}
	return nil
}

// secretsRefusal names --force in the refusal of a server that found
// secrets that the document did not have.
func secretsRefusal(err error) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "secrets_detected" {
		return err
	}
	var findings []secretscan.Finding
	if b, jsonErr := json.Marshal(apiErr.Details["findings"]); jsonErr == nil {
		_ = json.Unmarshal(b, &findings)
	}
	return plainError{&APIError{Status: apiErr.Status, Code: apiErr.Code, Message: secretsFound(findings).Error()}}
}

func secretsFound(findings []secretscan.Finding) error {
	return fmt.Errorf("the document has secrets: %s. Remove them. If they must stay, think about who can read this document, and run the command again with --force", secretscan.Describe(findings))
}

// securityNotice is the warning of a server that found that a document looks
// like a security incident, or "".
func securityNotice(payload map[string]any) string {
	notice, _ := payload["security_notice"].(map[string]any)
	message, _ := notice["message"].(string)
	return message
}
