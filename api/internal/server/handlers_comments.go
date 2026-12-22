package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/repo"
)

type commentMentionPrincipalType string

const (
	commentMentionPrincipalUser           commentMentionPrincipalType = "user"
	commentMentionPrincipalServiceAccount commentMentionPrincipalType = "service_account"
)

func (t commentMentionPrincipalType) authType() auth.PrincipalType {
	switch t {
	case commentMentionPrincipalUser:
		return auth.PrincipalUser
	case commentMentionPrincipalServiceAccount:
		return auth.PrincipalServiceAccount
	default:
		// Preserve an unknown wire value so repository validation rejects it.
		return auth.PrincipalType(t)
	}
}

type commentMentionPrincipalRef struct {
	Type commentMentionPrincipalType `json:"type"`
	ID   string                      `json:"id"`
}

type commentMentionRequest struct {
	Principal commentMentionPrincipalRef `json:"principal"`
	// Offset is the zero-based start in UTF-16 code units.
	Offset int64 `json:"offset"`
	// Length is the range length in UTF-16 code units.
	Length int64 `json:"length"`
}

type createCommentRequest struct {
	VersionID string `json:"version_id"`
	// Seq is the seq of the document that a text anchor is on: the page
	// shows the document at that seq. The anchor then follows the changes
	// after it. With no seq, the anchor is on the live document.
	Seq      *int64                  `json:"seq"`
	Body     string                  `json:"body"`
	Anchor   repo.Anchor             `json:"anchor"`
	Mentions []commentMentionRequest `json:"mentions"`
}

// anchorSeq gives the seq that the anchor is on. A seq that is not in the
// range of the live document gives the live seq.
func (in createCommentRequest) anchorSeq(live int64) int64 {
	if in.Seq != nil && *in.Seq >= 0 && *in.Seq < live {
		return *in.Seq
	}
	return live
}

type createCommentReplyRequest struct {
	Body     string                  `json:"body"`
	Mentions []commentMentionRequest `json:"mentions"`
}

type patchCommentRequest struct {
	Body     *string                  `json:"body"`
	Status   string                   `json:"status"`
	Mentions *[]commentMentionRequest `json:"mentions"`
	// Anchor moves a point comment to a new spot.
	Anchor *repo.Anchor `json:"anchor"`
	// BaseBody is the body that an edit started from. When set, and another
	// edit changed the body since, the patch fails with 409 comment_changed.
	BaseBody *string `json:"base_body"`
}

// maxCommentBodyRunes bounds a comment or reply body. Longer ones are pastes
// by mistake, and they stretch a thread without end.
const maxCommentBodyRunes = 20000

// pointTargetPattern is the allowed value of a point's target, a
// data-slashdocs-target value or an element id. The limits keep targets safe
// to match against stored HTML and to use in a selector.
var pointTargetPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// maxPointLabel bounds the name of a point's element.
const maxPointLabel = 128

// maxPagePixels bounds the page spot and the viewport width of a point.
const maxPagePixels = 10_000_000

// validCommentAnchor checks the anchor of a new thread: a text anchor needs a
// quote, and a point needs an element, by target or path, or else a page spot,
// which puts it on the body. Its fractions may lie outside the element's box,
// as far as live cursor views do. It rounds the fractions of a point to four
// decimals in place.
func validCommentAnchor(a *repo.Anchor) bool {
	p := a.Point
	if p == nil {
		return a.Quote != ""
	}
	if (p.Target == "" && p.Path == "" && p.ViewportW == nil) || (p.Target != "" && !pointTargetPattern.MatchString(p.Target)) ||
		!cursorPathPattern.MatchString(p.Path) || !plainText(p.Label, maxPointLabel) ||
		!viewFraction(p.X) || !viewFraction(p.Y) || !validPageSpot(p) {
		return false
	}
	p.X = math.Round(p.X*1e4) / 1e4
	p.Y = math.Round(p.Y*1e4) / 1e4
	return true
}

func viewFraction(v float64) bool {
	return v >= -maxViewFraction && v <= maxViewFraction
}

// validPageSpot accepts a point with no page spot, or with all of page_x,
// page_y and viewport_w, inside the page.
func validPageSpot(p *repo.AnchorPoint) bool {
	if p.PageX == nil && p.PageY == nil && p.ViewportW == nil {
		return true
	}
	within := func(v *float64) bool { return v != nil && *v >= 0 && *v <= maxPagePixels }
	return within(p.PageX) && within(p.PageY) && within(p.ViewportW) && *p.ViewportW > 0
}

// blankCommentBody reports whether body has nothing but white space, which
// shows as an empty comment.
func blankCommentBody(body string) bool {
	return strings.TrimSpace(body) == ""
}

// CreateComment godoc
// @Summary Create comment
// @Description Requests with non-empty mentions must use Content-Type application/vnd.slashdocs.comment-mentions+json so mixed-version deployments fail closed instead of dropping metadata.
// @Description The anchor is a text anchor with a non-empty quote, or a point: anchor.point names an element by target (its data-slashdocs-target value or id), path (its child-index path under the body), or both, and x and y are fractions of its box, from 0 to 1 inside it and from -1000 to 1000 in all. A point may also give page_x and page_y, the spot in CSS pixels from the top left of the page, with viewport_w, the viewport width: they place the pin when a later version no longer has the element, and they alone put a point on the body. The text fields of a point hold the start of the element's text, which finds the element again after the document changes.
// @Tags comments
// @Security bearerAuth
// @Security cookieAuth
// @Accept json,application/vnd.slashdocs.comment-mentions+json
// @Param id path string true "Document ID"
// @Param comment body createCommentRequest true "Comment body, anchor, and structured mentions"
// @Success 201 {object} commentResponse
// @Router /v1/documents/{id}/comments [post]
func (h handlers) createComment(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleCommenter) {
		return
	}
	p := current(c)
	var in createCommentRequest
	if !requireCommentJSON(c) {
		return
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid comment")
		return
	}
	if len(in.Mentions) > 0 && !requireStructuredCommentMediaType(c) {
		return
	}
	normalized, message := normalizeCommentBodyInput(in.Body)
	if message != "" {
		badRequest(c, message)
		return
	}
	in.Body = normalized
	if in.VersionID == "" || blankCommentBody(in.Body) || !validCommentAnchor(&in.Anchor) {
		badRequest(c, "invalid comment")
		return
	}
	d, err := h.deps.repository.GetDocument(c.Request.Context(), c.Param("id"))
	if err != nil {
		commentWriteError(c, err)
		return
	}
	seq := in.anchorSeq(d.Seq)
	cm, err := h.deps.repository.CreateComment(c.Request.Context(), c.Param("id"), in.VersionID, in.Body, in.Anchor, seq, *p, commentMentions(in.Mentions))
	if err != nil {
		commentWriteError(c, err)
		return
	}
	if seq < d.Seq {
		h.follow(c, cm.DocumentID)
	}
	incComment("created", cm.Status, actorType(c))
	h.announceThread(c, cm.ID, "created", cm.ID)
	c.JSON(http.StatusCreated, commentJSON(cm, cm.VersionID, nil, *p))
}

// ListComments godoc
// @Summary List comments
// @Tags comments
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Param status query string false "Thread status: open or resolved. Empty or all lists every thread. Replies travel with their thread."
// @Param version_id query string false "Version ID"
// @Success 200 {object} listResponse[commentResponse]
// @Router /v1/documents/{id}/comments [get]
func (h handlers) listComments(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleViewer) {
		return
	}
	status := c.Query("status")
	if status == "all" {
		status = ""
	}
	if status != "" && status != commentStatusOpen && status != commentStatusResolved {
		badRequest(c, "status must be open, resolved or all")
		return
	}
	versionID := c.Query("version_id")
	h.follow(c, c.Param("id"))
	items, err := h.deps.repository.ListComments(c.Request.Context(), c.Param("id"), status, versionID)
	if err != nil {
		internalErr(c, err)
		return
	}
	// Without the document, the comments are attached.
	d, _ := h.deps.repository.GetDocument(c.Request.Context(), c.Param("id"))
	placementVersionID := cmp.Or(versionID, d.CurrentVersionID)
	threads := commentsJSON(items, placementVersionID, h.placementOf(c.Request.Context(), d.Format, placementVersionID), *current(c))
	if !h.markUnread(c, threads) {
		return
	}
	c.JSON(http.StatusOK, listResponse[commentResponse]{Items: threads})
}

// markUnread sets Unread on the threads that the signed-in reader did not
// read. It answers the client when it fails.
func (h handlers) markUnread(c *gin.Context, threads []commentResponse) bool {
	reader := current(c)
	if reader.Type == auth.PrincipalAnonymous {
		return true
	}
	unread, err := h.deps.repository.UnreadCommentThreads(c.Request.Context(), c.Param("id"), *reader)
	if err != nil {
		internalErr(c, err)
		return false
	}
	for i := range threads {
		threads[i].Unread = slices.Contains(unread, threads[i].ID)
	}
	return true
}

// MarkCommentThreadRead godoc
// @Summary Mark comment thread read
// @Description Sets the caller's read time of a thread to now. The thread then shows as read to the caller until someone else adds a message to it. Only the thread's first comment takes a mark: a reply id answers 404.
// @Tags comments
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Param comment_id path string true "Thread ID, the id of the thread's first comment"
// @Success 204
// @Failure 404 {object} errorEnvelope "not_found: no such thread in the document"
// @Router /v1/documents/{id}/comments/{comment_id}/read [put]
func (h handlers) markCommentThreadRead(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleViewer) {
		return
	}
	err := h.deps.repository.MarkCommentThreadRead(c.Request.Context(), c.Param("id"), c.Param("comment_id"), *current(c))
	switch {
	case errors.Is(err, repo.ErrNotFound):
		c.JSON(http.StatusNotFound, errorResponse("not_found", "comment not found in document", nil))
	case err != nil:
		internalErr(c, err)
	default:
		c.Status(http.StatusNoContent)
	}
}

// CreateCommentReply godoc
// @Summary Create comment reply
// @Description Requests with non-empty mentions must use Content-Type application/vnd.slashdocs.comment-mentions+json so mixed-version deployments fail closed instead of dropping metadata.
// @Tags comments
// @Security bearerAuth
// @Security cookieAuth
// @Accept json,application/vnd.slashdocs.comment-mentions+json
// @Param id path string true "Document ID"
// @Param comment_id path string true "Parent Comment ID"
// @Param reply body createCommentReplyRequest true "Reply body and structured mentions"
// @Success 201 {object} commentResponse
// @Router /v1/documents/{id}/comments/{comment_id}/replies [post]
func (h handlers) createCommentReply(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleCommenter) {
		return
	}
	var in createCommentReplyRequest
	if !requireCommentJSON(c) {
		return
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid reply")
		return
	}
	if len(in.Mentions) > 0 && !requireStructuredCommentMediaType(c) {
		return
	}
	normalized, message := normalizeCommentBodyInput(in.Body)
	if message != "" {
		badRequest(c, message)
		return
	}
	in.Body = normalized
	if blankCommentBody(in.Body) {
		badRequest(c, "invalid reply")
		return
	}
	cm, err := h.deps.repository.CreateCommentReply(c.Request.Context(), c.Param("id"), c.Param("comment_id"), in.Body, *current(c), commentMentions(in.Mentions))
	if err != nil {
		commentWriteError(c, err)
		return
	}
	incComment("created", cm.Status, actorType(c))
	h.announceThread(c, cm.RootCommentID, "replied", cm.ID)
	c.JSON(http.StatusCreated, commentJSON(cm, "", nil, *current(c)))
}

// PatchComment godoc
// @Summary Update comment
// @Description Any request containing the mentions key, including an empty array, must use Content-Type application/vnd.slashdocs.comment-mentions+json so mixed-version deployments fail closed. An anchor with a point moves a point comment to a new spot. Text comments follow their text.
// @Tags comments
// @Security bearerAuth
// @Security cookieAuth
// @Accept json,application/vnd.slashdocs.comment-mentions+json
// @Param id path string true "Document ID"
// @Param comment_id path string true "Comment ID"
// @Param update body patchCommentRequest true "Fields to update; omitted mentions are preserved unless the body changes"
// @Success 200 {object} commentResponse
// @Failure 409 {object} errorEnvelope "comment_changed: the body is no longer base_body"
// @Failure 429 {object} errorEnvelope
// @Router /v1/documents/{id}/comments/{comment_id} [patch]
func (h handlers) patchComment(c *gin.Context) {
	cm, ok := h.loadCommentInDocument(c, c.Param("id"), c.Param("comment_id"))
	if !ok || !h.needDocRole(c, c.Param("id"), repo.RoleCommenter) {
		return
	}
	var in patchCommentRequest
	if !requireCommentJSON(c) {
		return
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	if in.Mentions != nil && !requireStructuredCommentMediaType(c) {
		return
	}
	if message := normalizePatchCommentRequest(&in); message != "" {
		badRequest(c, message)
		return
	}
	// Editing a comment's text or mentions is strictly restricted to authoredBy
	// so an owner/editor's agent cannot overwrite a human comment's body while
	// retaining human attribution. Editors/owners may still resolve, reopen, or
	// move pins on any comment.
	isBodyEdit := in.Body != nil || in.Mentions != nil
	if !h.authorizeCommentPatch(c, cm, isBodyEdit) {
		return
	}
	if in.Anchor != nil && !h.validCommentMove(c, in.Anchor) {
		return
	}
	var mentions *[]repo.CommentMention
	if in.Mentions != nil {
		converted := commentMentions(*in.Mentions)
		mentions = &converted
	}
	cm, err := h.deps.repository.UpdateComment(c.Request.Context(), c.Param("comment_id"), repo.CommentUpdate{Body: in.Body, BaseBody: in.BaseBody, Status: in.Status, Mentions: mentions, Anchor: in.Anchor})
	if err != nil {
		commentWriteError(c, err)
		return
	}
	event := patchCommentEventName(in)
	incComment(event, cm.Status, actorType(c))
	h.announceThread(c, cm.RootCommentID, event, cm.ID)
	c.JSON(http.StatusOK, commentJSON(cm, cm.VersionID, nil, *current(c)))
}

func patchCommentEventName(in patchCommentRequest) string {
	switch in.Status {
	case commentStatusResolved:
		return "resolved"
	case commentStatusOpen:
		return "reopened"
	}
	if in.Anchor != nil && in.Body == nil {
		return "moved"
	}
	return "updated"
}

func normalizePatchCommentRequest(in *patchCommentRequest) string {
	if in.Body != nil {
		normalized, message := normalizeCommentBodyInput(*in.Body)
		if message != "" {
			return message
		}
		in.Body = &normalized
	}
	// Older CLI versions sent body:"" alongside a status change. The previous
	// handler treated that as omitted, so retain the behavior across upgrades.
	if in.Body != nil && *in.Body == "" && in.Status != "" && in.Mentions == nil {
		in.Body = nil
	}
	switch {
	case in.Body != nil && blankCommentBody(*in.Body):
		return "comment body cannot be empty"
	case in.Status != "" && in.Status != commentStatusOpen && in.Status != commentStatusResolved:
		return "invalid comment status"
	case patchIsEmpty(in):
		return "nothing to update"
	default:
		return ""
	}
}

func normalizeCommentBodyInput(body string) (string, string) {
	normalized := repo.NormalizeCommentBody(body)
	if normalized != body {
		return "", "legacy mention markers are not supported; reload the client and try again"
	}
	if utf8.RuneCountInString(normalized) > maxCommentBodyRunes {
		return "", fmt.Sprintf("comment is too long (at most %d characters)", maxCommentBodyRunes)
	}
	return normalized, ""
}

// patchIsEmpty tells that a comment patch changes nothing.
func patchIsEmpty(in *patchCommentRequest) bool {
	return in.Body == nil && in.Status == "" && in.Mentions == nil && in.Anchor == nil
}

// validCommentMove checks a new spot for a comment: only a point thread
// moves, and only to another valid point. A text comment follows its text
// (see followAnchors).
func (h handlers) validCommentMove(c *gin.Context, a *repo.Anchor) bool {
	if a.Point == nil || !validCommentAnchor(a) {
		badRequest(c, "invalid comment anchor")
		return false
	}
	cm, err := h.deps.repository.GetComment(c.Request.Context(), c.Param("comment_id"))
	if err != nil {
		commentWriteError(c, err)
		return false
	}
	if cm.Anchor.Point == nil || cm.ParentCommentID != "" {
		badRequest(c, "only a point comment can move")
		return false
	}
	return true
}

func commentMentions(items []commentMentionRequest) []repo.CommentMention {
	out := make([]repo.CommentMention, 0, len(items))
	for _, item := range items {
		out = append(out, repo.CommentMention{
			Principal:   auth.Principal{Type: item.Principal.Type.authType(), ID: item.Principal.ID},
			OffsetUTF16: item.Offset,
			LengthUTF16: item.Length,
		})
	}
	return out
}

func commentWriteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, repo.ErrInvalidCommentBody):
		badRequest(c, "comment body cannot be empty")
	case errors.Is(err, repo.ErrInvalidCommentMention):
		badRequest(c, "invalid comment mention")
	case errors.Is(err, repo.ErrNotFound):
		notFound(c)
	case errors.Is(err, repo.ErrConflict):
		c.JSON(http.StatusConflict, errorResponse("comment_changed", "the comment changed since base_body; load it and try again", nil))
	default:
		internalErr(c, err)
	}
}

// DeleteComment godoc
// @Summary Delete comment
// @Tags comments
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Param comment_id path string true "Comment ID"
// @Success 204
// @Router /v1/documents/{id}/comments/{comment_id} [delete]
func (h handlers) deleteComment(c *gin.Context) {
	cm, ok := h.canDeleteComment(c, c.Param("id"), c.Param("comment_id"))
	if !ok {
		return
	}
	if err := h.deps.repository.DeleteComment(c.Request.Context(), cm.ID); err != nil {
		internalErr(c, err)
		return
	}
	incComment("deleted", labelUnknown, actorType(c))
	h.announceThread(c, cm.RootCommentID, "deleted", cm.ID)
	c.Status(http.StatusNoContent)
}

// allowedCommentReactions is the closed set of reaction slugs. Values are
// stable ASCII identifiers rather than literal emoji so they survive URLs,
// logs, and font differences, and each client picks its own glyph.
//
// This check is load-bearing rather than cosmetic: the MCP adapter passes tool
// arguments straight to c.Param without a router match, so nothing else stands
// between an agent-supplied value and the database.
var allowedCommentReactions = map[string]bool{
	"+1": true, "-1": true, "laugh": true, "hooray": true,
	"confused": true, "heart": true, "rocket": true, "eyes": true,
	"plus": true,
}

// commentInDocument loads a comment and confirms it belongs to docID. Callers
// must check the document role first; a missing comment and a comment in
// another document deliberately share one 404 so the response cannot be used
// to probe for comment IDs outside the document the caller named.
func (h handlers) commentInDocument(c *gin.Context, docID, commentID string) (repo.Comment, bool) {
	cm, err := h.deps.repository.GetComment(c.Request.Context(), commentID)
	if err != nil && !errors.Is(err, repo.ErrNotFound) {
		internalErr(c, err)
		return repo.Comment{}, false
	}
	if err != nil || cm.DocumentID != docID {
		c.JSON(http.StatusNotFound, errorResponse("not_found", "comment not found in document", nil))
		return repo.Comment{}, false
	}
	return cm, true
}

// PutCommentReaction godoc
// @Summary Add comment reaction
// @Description Adds the caller's reaction to a comment or reply. Repeating the same reaction is a no-op.
// @Tags comments
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Param comment_id path string true "Comment ID"
// @Param emoji path string true "Reaction slug" Enums(+1, -1, laugh, hooray, confused, heart, rocket, eyes, plus)
// @Success 204
// @Router /v1/documents/{id}/comments/{comment_id}/reactions/{emoji} [put]
func (h handlers) putCommentReaction(c *gin.Context) {
	h.writeCommentReaction(c, "reacted", h.deps.repository.PutCommentReaction)
}

// DeleteCommentReaction godoc
// @Summary Remove comment reaction
// @Description Removes the caller's reaction from a comment or reply. Removing an absent reaction is a no-op.
// @Tags comments
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Param comment_id path string true "Comment ID"
// @Param emoji path string true "Reaction slug" Enums(+1, -1, laugh, hooray, confused, heart, rocket, eyes, plus)
// @Success 204
// @Router /v1/documents/{id}/comments/{comment_id}/reactions/{emoji} [delete]
func (h handlers) deleteCommentReaction(c *gin.Context) {
	h.writeCommentReaction(c, "unreacted", h.deps.repository.DeleteCommentReaction)
}

// reactionWrite is the shape both reaction mutations share, so each handler
// names the repository method it means instead of passing a flag for the
// helper to branch on.
type reactionWrite func(ctx context.Context, commentID string, principal auth.Principal, emoji string) error

// writeCommentReaction backs both reaction verbs. Both are idempotent, so both
// answer 204 whether or not the row already existed.
func (h handlers) writeCommentReaction(c *gin.Context, action string, write reactionWrite) {
	docID, commentID := c.Param("id"), c.Param("comment_id")
	emoji := c.Param("emoji")
	if !allowedCommentReactions[emoji] {
		badRequest(c, "unsupported reaction")
		return
	}
	// Role before comment lookup: needDocRole authorizes the document in the
	// URL but says nothing about which document the comment belongs to, so the
	// membership check below is what actually confines the write.
	if !h.needDocRole(c, docID, repo.RoleCommenter) {
		return
	}
	cm, ok := h.commentInDocument(c, docID, commentID)
	if !ok {
		return
	}
	if err := write(c.Request.Context(), commentID, *current(c), emoji); err != nil {
		internalErr(c, err)
		return
	}
	h.announceThread(c, cm.RootCommentID, action, cm.ID)
	c.Status(http.StatusNoContent)
}

// loadCommentInDocument fetches a comment and confirms it belongs to docID,
// answering the client on every failure path.
//
// Distinct from commentInDocument above, which the reaction handlers use: this
// one runs before any document-role check, so it reports a missing comment as
// 403 and a cross-document one as 404. That split is only safe because the
// caller has not yet established the caller's access, and it is why the two
// helpers are not merged.
func (h handlers) loadCommentInDocument(c *gin.Context, docID, commentID string) (repo.Comment, bool) {
	cm, err := h.deps.repository.GetComment(c.Request.Context(), commentID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			forbidden(c, "comment access required")
			return repo.Comment{}, false
		}
		internalErr(c, err)
		return repo.Comment{}, false
	}
	if cm.DocumentID != docID {
		c.JSON(http.StatusNotFound, errorResponse("not_found", "comment not found in document", nil))
		return repo.Comment{}, false
	}
	return cm, true
}

// authoredBy reports whether p may edit or delete cm as its author. A person
// in the web UI may manage both their own comments and comments written by
// their own agent, whereas an agent may only edit or delete agent-authored
// comments of the same principal (preventing an agent from overwriting a human
// comment while retaining human attribution).
func authoredBy(cm repo.Comment, p auth.Principal) bool {
	if cm.Author.Type != p.Type || cm.Author.ID != p.ID {
		return false
	}
	if p.IsAgent() {
		return cm.Author.IsAgent()
	}
	return true
}

func (h handlers) canDeleteComment(c *gin.Context, docID, commentID string) (repo.Comment, bool) {
	cm, ok := h.loadCommentInDocument(c, docID, commentID)
	if !ok || !h.needDocRole(c, docID, repo.RoleCommenter) {
		return repo.Comment{}, false
	}
	if authoredBy(cm, *current(c)) {
		return cm, true
	}
	forbidden(c, "only the comment author can delete this comment")
	return repo.Comment{}, false
}

func (h handlers) authorizeCommentPatch(c *gin.Context, cm repo.Comment, bodyEdit bool) bool {
	p := current(c)
	if authoredBy(cm, *p) {
		return true
	}
	if bodyEdit {
		forbidden(c, "only the comment author can edit this comment")
		return false
	}
	role, err := h.deps.repository.RoleForDocument(c.Request.Context(), *p, cm.DocumentID)
	if err != nil {
		internalErr(c, err)
		return false
	}
	if role == repo.RoleOwner || role == repo.RoleEditor {
		return true
	}
	if groupMembershipUnavailable(p) {
		groupMembershipUnavailableResponse(c)
		return false
	}
	forbidden(c, "comment access required")
	return false
}
