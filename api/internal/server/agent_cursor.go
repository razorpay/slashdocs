package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/razorpay/slashdocs/api/internal/repo"
)

const maxAgentTarget = 256

type agentIdentity struct {
	Agent   string `json:"agent,omitempty" enums:"codex,claude,cursor,grok"`
	Session string `json:"session,omitempty"`
}

type agentCursorRequest struct {
	agentIdentity
	State     string `json:"state" binding:"required" enums:"looking,editing,done"`
	ElementID string `json:"element_id,omitempty" maxLength:"256"`
	Text      string `json:"text,omitempty" maxLength:"256"`
	Message   string `json:"message,omitempty" maxLength:"100"`
}

func (in agentIdentity) validate() error {
	switch in.Agent {
	case "", "codex", "claude", "cursor", "grok":
	default:
		return errors.New("agent must be codex, claude, cursor or grok")
	}
	if in.Session != "" && !presenceSessionPattern.MatchString(in.Session) {
		return errors.New("session must be 8 to 64 letters, digits, underscores or hyphens")
	}
	return nil
}

func (in agentCursorRequest) validate() error {
	if err := in.agentIdentity.validate(); err != nil {
		return err
	}
	if !plainText(in.Message, maxCursorMessage) {
		return errors.New("message must be plain text of at most 100 characters")
	}
	switch in.State {
	case "looking", "editing":
		target := cmp.Or(in.ElementID, in.Text)
		if (in.ElementID != "" && in.Text != "") || strings.TrimSpace(target) == "" || !plainText(target, maxAgentTarget) {
			return errors.New("send either element_id or text as plain text of 1 to 256 characters")
		}
	case "done":
		if in.Text != "" || in.ElementID != "" {
			return errors.New("omit element_id and text for done")
		}
	default:
		return errors.New("state must be looking, editing or done")
	}
	return nil
}

// PostAgentCursor godoc
// @Summary Show an agent cursor on the live document
// @Description Requires editor access. Use looking or editing with either an HTML element_id or unique visible text. Send done without a target to clear the cursor. Reuse session across calls for the same agent. The server relays the cursor to current readers without storing it.
// @Tags documents
// @Security bearerAuth
// @Security cookieAuth
// @Accept json
// @Param id path string true "Document ID"
// @Param body body agentCursorRequest true "Agent cursor"
// @Success 204
// @Failure 400 {object} errorEnvelope
// @Failure 401 {object} errorEnvelope
// @Failure 403 {object} errorEnvelope
// @Failure 404 {object} errorEnvelope
// @Failure 429 {object} errorEnvelope
// @Router /v1/documents/{id}/agent-cursor [post]
func (h handlers) postAgentCursor(c *gin.Context) {
	docID := c.Param("id")
	if !h.deps.agentCursorLimit.check(c) || !h.needDocRole(c, docID, repo.RoleEditor) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxCursorBytes))
	var in agentCursorRequest
	if err != nil || json.Unmarshal(body, &in) != nil {
		badRequest(c, "invalid agent cursor")
		return
	}
	if err := in.validate(); err != nil {
		badRequest(c, err.Error())
		return
	}
	doc, err := h.deps.repository.GetDocument(c.Request.Context(), docID)
	switch {
	case errors.Is(err, repo.ErrNotFound):
		notFound(c)
	case err != nil:
		internalErr(c, err)
	default:
		if err := h.relayAgentCursor(c, in, doc.CurrentVersionID, doc.Seq); err != nil {
			internalErr(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func (h handlers) relayAgentCursor(c *gin.Context, in agentCursorRequest, version string, seq int64) error {
	data, err := json.Marshal(struct {
		agentCursorRequest
		VersionID string `json:"version_id"`
		Seq       int64  `json:"seq"`
	}{in, version, seq})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), liveEventWriteTimeout)
	defer cancel()
	return h.deps.documentKVEvents.Relay(ctx, repo.DocumentKVEvent{
		DocumentID: c.Param("id"), Kind: repo.DocumentEventAgent, Data: data, UpdatedBy: current(c),
	})
}
