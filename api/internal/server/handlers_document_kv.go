package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/repo"
)

const (
	maxKVKeyBytes     = 128
	maxKVValueBytes   = 64 * 1024
	maxKVPatchBytes   = 256 * 1024
	maxKVPatchChanges = 256
)

func (h handlers) listDocumentKV(c *gin.Context) {
	docID := c.Param("id")
	role, ok := h.docRole(c, docID, repo.RoleViewer)
	if !ok {
		return
	}
	out, err := h.deps.repository.ListDocumentKV(c.Request.Context(), docID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			notFound(c)
			return
		}
		internalErr(c, err)
		return
	}
	if p := current(c); p.Type != auth.PrincipalAnonymous {
		out.Reader = &repo.Person{ID: p.ID, Name: p.Name, PictureURL: p.PictureURL, Role: role}
	}
	c.JSON(http.StatusOK, out)
}

// patchDocumentKV writes KV keys. A key that starts with by:, an id and a
// colon belongs to that person: only they write it, whatever their role,
// so that each person votes or rates once and nobody votes for another.
// Commenters write only their own keys, and editors write the other keys
// too.
func (h handlers) patchDocumentKV(c *gin.Context) {
	docID := c.Param("id")
	role, ok := h.docRole(c, docID, repo.RoleCommenter)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxKVPatchBytes+1)
	var in struct {
		Set    map[string]json.RawMessage `json:"set"`
		Delete []string                   `json:"delete"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(err.Error(), "http: request body too large") {
			c.JSON(http.StatusRequestEntityTooLarge, errorResponse("payload_too_large", "KV patch exceeds 256 KiB", nil))
			return
		}
		badRequest(c, "invalid KV patch")
		return
	}
	set, deleteKeys, ok := normalizeKVPatch(c, in.Set, in.Delete)
	if !ok {
		return
	}
	p := *current(c)
	switch {
	case !ownKeys(p, set, deleteKeys):
		forbidden(c, "a by: key belongs to its person")
		return
	case !atLeast(role, repo.RoleEditor) && !onlyByKeys(set, deleteKeys):
		denyDocRole(c, repo.RoleEditor)
		return
	}
	out, err := h.deps.repository.PatchDocumentKV(c.Request.Context(), docID, set, deleteKeys, p)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			notFound(c)
			return
		}
		internalErr(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func normalizeKVPatch(c *gin.Context, inSet map[string]json.RawMessage, inDelete []string) (map[string]json.RawMessage, []string, bool) {
	set := map[string]json.RawMessage{}
	deleteSeen := map[string]bool{}
	var deleteKeys []string
	for key, raw := range inSet {
		if !validKVKey(key) {
			badRequest(c, "invalid KV key")
			return nil, nil, false
		}
		if isJSONNull(raw) {
			if !deleteSeen[key] {
				deleteSeen[key] = true
				deleteKeys = append(deleteKeys, key)
			}
			continue
		}
		if len(raw) > maxKVValueBytes {
			c.JSON(http.StatusRequestEntityTooLarge, errorResponse("payload_too_large", "KV value exceeds 64 KiB", nil))
			return nil, nil, false
		}
		set[key] = append(json.RawMessage(nil), raw...)
	}
	for _, key := range inDelete {
		if !validKVKey(key) {
			badRequest(c, "invalid KV key")
			return nil, nil, false
		}
		delete(set, key)
		if !deleteSeen[key] {
			deleteSeen[key] = true
			deleteKeys = append(deleteKeys, key)
		}
	}
	if len(set)+len(deleteKeys) > maxKVPatchChanges {
		c.JSON(http.StatusRequestEntityTooLarge, errorResponse("payload_too_large", "KV patch has too many keys", nil))
		return nil, nil, false
	}
	return set, deleteKeys, true
}

// ownKeys tells if each by: key of a patch is a key of p's own.
func ownKeys(p auth.Principal, set map[string]json.RawMessage, deleteKeys []string) bool {
	mine := "by:" + p.ID + ":"
	known := p.Type != auth.PrincipalAnonymous && p.ID != ""
	return eachKey(set, deleteKeys, func(key string) bool {
		return !strings.HasPrefix(key, "by:") || known && strings.HasPrefix(key, mine)
	})
}

// onlyByKeys tells if each key of a patch is a by: key.
func onlyByKeys(set map[string]json.RawMessage, deleteKeys []string) bool {
	return eachKey(set, deleteKeys, func(key string) bool { return strings.HasPrefix(key, "by:") })
}

// eachKey tells if ok holds for each key that a patch sets or deletes.
func eachKey(set map[string]json.RawMessage, deleteKeys []string, ok func(string) bool) bool {
	for key := range set {
		if !ok(key) {
			return false
		}
	}
	for _, key := range deleteKeys {
		if !ok(key) {
			return false
		}
	}
	return true
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.EqualFold(strings.TrimSpace(string(raw)), "null")
}

func validKVKey(key string) bool {
	if key == "" || len(key) > maxKVKeyBytes {
		return false
	}
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			continue
		}
		switch r {
		case '.', '_', ':', '-':
			continue
		default:
			return false
		}
	}
	return true
}
