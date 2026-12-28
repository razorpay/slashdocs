package server

import (
	"cmp"
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/razorpay/slashdocs/api/internal/repo"
)

// Limits of a highlight request. The reader's limit per document is
// repo.MaxHighlights.
const (
	maxHighlightQuoteRunes   = 20000
	maxHighlightContextRunes = 1000
	maxHighlightPathBytes    = 4096
	maxHighlightTrims        = 100
	maxHighlightTrimAnchors  = 2
)

var highlightColors = map[string]bool{"green": true, "amber": true, "red": true}

// highlightResponse is the API shape of a private highlight. It names no
// owner: only the owner ever gets one.
type highlightResponse struct {
	ID                 string                    `json:"id"`
	DocumentID         string                    `json:"document_id"`
	CreatedOnVersionID string                    `json:"created_on_version_id"`
	Color              string                    `json:"color" enums:"green,amber,red"`
	Anchor             repo.Anchor               `json:"anchor"`
	CurrentPlacement   *commentPlacementResponse `json:"current_placement,omitempty"`
	CreatedAt          string                    `json:"created_at"`
	UpdatedAt          string                    `json:"updated_at"`
}

type highlightTrimRequest struct {
	ID      string        `json:"id"`
	Anchors []repo.Anchor `json:"anchors"`
}

type createHighlightRequest struct {
	VersionID string `json:"version_id"`
	// Seq is the seq of the document that the anchor is on, as for a comment.
	Seq    *int64      `json:"seq"`
	Color  string      `json:"color" enums:"green,amber,red"`
	Anchor repo.Anchor `json:"anchor"`
	// Trims are the caller's older highlights that the new one overlaps. A
	// trim with no anchors deletes its highlight, one anchor replaces the
	// anchor, and two split it. An id that is not the caller's highlight in
	// the document is skipped.
	Trims []highlightTrimRequest `json:"trims"`
}

// anchorSeq gives the seq that the anchor is on, as createCommentRequest does.
func (in createHighlightRequest) anchorSeq(live int64) int64 {
	return createCommentRequest{Seq: in.Seq}.anchorSeq(live)
}

type patchHighlightRequest struct {
	Color string `json:"color" enums:"green,amber,red"`
}

// validHighlightAnchor accepts a text anchor with a quote, and bounds its
// fields. A highlight is never a point.
func validHighlightAnchor(a repo.Anchor) bool {
	return a.Point == nil && a.Quote != "" &&
		utf8.RuneCountInString(a.Quote) <= maxHighlightQuoteRunes &&
		utf8.RuneCountInString(a.Prefix) <= maxHighlightContextRunes &&
		utf8.RuneCountInString(a.Suffix) <= maxHighlightContextRunes &&
		len(a.DOMPath) <= maxHighlightPathBytes &&
		a.StartOffset >= 0 && a.EndOffset >= a.StartOffset
}

// validHighlightTrims checks the trims of a create: their number, ids,
// anchors, and that no id repeats.
func validHighlightTrims(trims []highlightTrimRequest) bool {
	if len(trims) > maxHighlightTrims {
		return false
	}
	seen := map[string]bool{}
	for _, t := range trims {
		if t.ID == "" || len(t.ID) > 128 || seen[t.ID] || len(t.Anchors) > maxHighlightTrimAnchors {
			return false
		}
		seen[t.ID] = true
		for _, a := range t.Anchors {
			if !validHighlightAnchor(a) {
				return false
			}
		}
	}
	return true
}

func highlightWriteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, repo.ErrNotFound):
		notFound(c)
	case errors.Is(err, repo.ErrTooManyHighlights):
		badRequest(c, "too many highlights in this document")
	default:
		internalErr(c, err)
	}
}

// highlightJSON gives the API shape of a highlight. A highlight is placed as
// a comment is (commentPlacement): it is attached on the version that it was
// made on, and elsewhere when its quote is placed on the version.
func highlightJSON(h repo.Highlight, placementVersionID string, doc *placementDoc) highlightResponse {
	placementVersionID = cmp.Or(placementVersionID, h.VersionID)
	status, confidence, matched := commentPlacement(repo.Comment{VersionID: h.VersionID, Anchor: h.Anchor, SelectedText: h.Anchor.Quote}, placementVersionID, doc)
	return highlightResponse{
		ID:                 h.ID,
		DocumentID:         h.DocumentID,
		CreatedOnVersionID: h.VersionID,
		Color:              h.Color,
		Anchor:             h.Anchor,
		CurrentPlacement: &commentPlacementResponse{
			VersionID:   placementVersionID,
			Status:      status,
			Anchor:      h.Anchor,
			MatchedText: matched,
			Confidence:  confidence,
		},
		CreatedAt: h.CreatedAt,
		UpdatedAt: h.UpdatedAt,
	}
}

// ListHighlights godoc
// @Summary List highlights
// @Description Lists the caller's private highlights of the document. A highlight is never shown to another reader, whatever their role.
// @Tags highlights
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Success 200 {object} listResponse[highlightResponse]
// @Router /v1/documents/{id}/highlights [get]
func (h handlers) listHighlights(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleViewer) {
		return
	}
	h.follow(c, c.Param("id"))
	items, err := h.deps.repository.ListHighlights(c.Request.Context(), c.Param("id"), *current(c))
	if err != nil {
		internalErr(c, err)
		return
	}
	d, err := h.deps.repository.GetDocument(c.Request.Context(), c.Param("id"))
	if err != nil {
		internalErr(c, err)
		return
	}
	doc := h.placementOf(c.Request.Context(), d.Format, d.CurrentVersionID)
	out := make([]highlightResponse, 0, len(items))
	for _, item := range items {
		out = append(out, highlightJSON(item, d.CurrentVersionID, doc))
	}
	c.JSON(http.StatusOK, listResponse[highlightResponse]{Items: out})
}

// CreateHighlight godoc
// @Summary Create highlight
// @Description Makes a private highlight of a text anchor, and applies the trims to the caller's older highlights that it overlaps, in one transaction. If any part fails, nothing changes. A reader has at most 1000 highlights in a document, a quote has at most 20000 characters, and a request has at most 100 trims of at most 2 anchors.
// @Tags highlights
// @Security bearerAuth
// @Security cookieAuth
// @Accept json
// @Param id path string true "Document ID"
// @Param highlight body createHighlightRequest true "Color, anchor and trims"
// @Success 201 {object} highlightResponse
// @Failure 429 {object} errorEnvelope
// @Router /v1/documents/{id}/highlights [post]
func (h handlers) createHighlight(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleViewer) {
		return
	}
	var in createHighlightRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid highlight")
		return
	}
	if in.VersionID == "" || !highlightColors[in.Color] || !validHighlightAnchor(in.Anchor) || !validHighlightTrims(in.Trims) {
		badRequest(c, "invalid highlight")
		return
	}
	d, err := h.deps.repository.GetDocument(c.Request.Context(), c.Param("id"))
	if err != nil {
		highlightWriteError(c, err)
		return
	}
	trims := make([]repo.HighlightTrim, 0, len(in.Trims))
	for _, t := range in.Trims {
		trims = append(trims, repo.HighlightTrim{ID: t.ID, Anchors: t.Anchors})
	}
	seq := in.anchorSeq(d.Seq)
	hl, err := h.deps.repository.CreateHighlight(c.Request.Context(), c.Param("id"), in.VersionID, in.Color, in.Anchor, seq, trims, *current(c))
	if err != nil {
		highlightWriteError(c, err)
		return
	}
	if seq < d.Seq {
		h.follow(c, hl.DocumentID)
	}
	c.JSON(http.StatusCreated, highlightJSON(hl, hl.VersionID, nil))
}

// PatchHighlight godoc
// @Summary Recolor highlight
// @Description Changes the color of the caller's highlight. A highlight of another reader or document answers 404, as an id that does not exist.
// @Tags highlights
// @Security bearerAuth
// @Security cookieAuth
// @Accept json
// @Param id path string true "Document ID"
// @Param highlight_id path string true "Highlight ID"
// @Param update body patchHighlightRequest true "The new color"
// @Success 200 {object} highlightResponse
// @Failure 404 {object} errorEnvelope
// @Failure 429 {object} errorEnvelope
// @Router /v1/documents/{id}/highlights/{highlight_id} [patch]
func (h handlers) patchHighlight(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleViewer) {
		return
	}
	var in patchHighlightRequest
	if err := c.ShouldBindJSON(&in); err != nil || !highlightColors[in.Color] {
		badRequest(c, "invalid highlight")
		return
	}
	hl, err := h.deps.repository.UpdateHighlightColor(c.Request.Context(), c.Param("id"), c.Param("highlight_id"), in.Color, *current(c))
	if err != nil {
		highlightWriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, highlightJSON(hl, hl.VersionID, nil))
}

// DeleteHighlight godoc
// @Summary Delete highlight
// @Description Deletes the caller's highlight. A highlight of another reader or document answers 404, as an id that does not exist.
// @Tags highlights
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Param highlight_id path string true "Highlight ID"
// @Success 204
// @Failure 404 {object} errorEnvelope
// @Failure 429 {object} errorEnvelope
// @Router /v1/documents/{id}/highlights/{highlight_id} [delete]
func (h handlers) deleteHighlight(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleViewer) {
		return
	}
	if err := h.deps.repository.DeleteHighlight(c.Request.Context(), c.Param("id"), c.Param("highlight_id"), *current(c)); err != nil {
		highlightWriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
