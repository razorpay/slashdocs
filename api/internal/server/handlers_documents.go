package server

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/blob"
	"github.com/razorpay/slashdocs/api/internal/repo"
	"github.com/razorpay/slashdocs/internal/expiry"
	"github.com/razorpay/slashdocs/internal/render"
	"github.com/razorpay/slashdocs/internal/textedit"
)

// createDocumentResponse is the payload of POST /v1/documents.
type createDocumentResponse struct {
	ID                string             `json:"id"`
	CurrentVersionID  string             `json:"current_version_id"`
	FolderID          string             `json:"folder_id,omitempty"`
	PermissionWarning *permissionWarning `json:"permission_warning,omitempty"`
	DefaultGrant      *defaultGrant      `json:"default_grant,omitempty"`
	// ExpiresAt is when the server deletes the document. A document without
	// it is kept.
	ExpiresAt      string          `json:"expires_at,omitempty"`
	SecurityNotice *securityNotice `json:"security_notice,omitempty"`
}

// defaultGrant reports the server-applied default "anyone" grant so clients
// can explain the exposure to their users and revoke it by id.
type defaultGrant struct {
	GrantID   string                `json:"grant_id"`
	Principal defaultGrantPrincipal `json:"principal"`
	Role      repo.Role             `json:"role"`
}

type defaultGrantPrincipal struct {
	Type auth.PrincipalType `json:"type"`
}

// CreateDocument godoc
// @Summary Create document
// @Tags documents
// @Security bearerAuth
// @Security cookieAuth
// @Accept multipart/form-data
// @Produce json
// @Param title formData string true "Document title"
// @Param file formData file true "The source of the document: single-file HTML, or a file in another format"
// @Param format formData string false "The format of the source, for good: html, markdown, mdx, text, csv, tsv, notebook, or a programming language such as go. The default is the format of the file name, and html for a name of no known format."
// @Param folder_id formData string false "The folder for the document. The caller needs editor on it. The default is the root."
// @Param default_permission formData string false "Default sharing applied at create: viewer, commenter, editor or private. Overrides the server-wide default."
// @Param expires_in formData string false "Delete the document after this period from now: a whole number and min, h, d, w or mo, as in 7d. From 1 minute to 3650 days. Not with expires_at."
// @Param expires_at formData string false "Delete the document after this RFC 3339 time. Not with expires_in."
// @Param allow_secrets formData bool false "Keep the secrets that the server finds in the file, such as API keys. Without it, a file with secrets gets 422 secrets_detected."
// @Description When the document looks like a security incident, the server does not apply the default sharing, and security_notice says so.
// @Success 201 {object} createDocumentResponse
// @Failure 422 {object} errorEnvelope
// @Router /v1/documents [post]
func (h handlers) createDocument(c *gin.Context) {
	p := current(c)
	html, err := readMultipartFile(c, "file")
	if errors.Is(err, errPayloadTooLarge) {
		c.JSON(http.StatusRequestEntityTooLarge, errorResponse("payload_too_large", "HTML file exceeds 50 MiB", nil))
		return
	}
	if err != nil {
		badRequest(c, "invalid document upload")
		return
	}
	if !utf8.Valid(html) {
		badRequest(c, errHTMLNotUTF8)
		return
	}
	format, ok := uploadFormat(c)
	if !ok {
		badRequest(c, "format must be html, markdown, mdx, text, csv, tsv, notebook, or a programming language")
		return
	}
	allowSecrets := c.PostForm(allowSecretsField) == "true"
	if refused, ok := asSecretsError(checkSecrets(allowSecrets, nil, html)); ok {
		secretsDetected(c, refused)
		return
	}
	title := c.PostForm("title")
	// The request override beats the server-wide default regardless of
	// deployment mode: only the server env is org-gated (at startup), because
	// a caller who sets the field makes an explicit per-document choice.
	permission, ok := h.createPermission(c)
	if !ok {
		return
	}
	if title == "" {
		badRequest(c, "invalid document upload")
		return
	}
	options, ok := h.createOptions(c)
	if !ok {
		return
	}
	folderID := c.PostForm("folder_id")
	if folderID != "" && !h.needFolderRole(c, folderID, repo.RoleEditor) {
		return
	}
	// A document that looks like a security incident gets no default
	// sharing. This is the only time that the check changes access.
	verdict := h.checkSafety(c, func() string { return textedit.AddedText(nil, html) })
	if refused, ok := asSecretsError(verdict.refuseSecrets(allowSecrets)); ok {
		h.logSafety(c, verdict, "", "")
		secretsDetected(c, refused)
		return
	}
	if verdict.isIncident() {
		permission = repo.RoleNone
	}
	observeHTML("document_create", len(html))
	d, _, err := h.deps.repository.CreateDocument(c.Request.Context(), *p, title, folderID, format, html, options...)
	if err != nil {
		createDocumentErr(c, err)
		return
	}
	h.logSafety(c, verdict, d.ID, d.CurrentVersionID)
	incDocument("created", actorType(c))
	h.createdWithExpiry(c, d)
	incVersion("created_initial", actorType(c))
	granted, ok := h.createDefaultGrant(c, d.ID, permission)
	if !ok {
		return
	}
	warning := h.folderDocumentWarning(c, folderID, d.Owner)
	c.JSON(http.StatusCreated, createDocumentResponse{
		ID:                d.ID,
		CurrentVersionID:  d.CurrentVersionID,
		FolderID:          folderID,
		PermissionWarning: warning,
		DefaultGrant:      granted,
		ExpiresAt:         d.ExpiresAt,
		SecurityNotice:    createNotice(verdict, warning != nil),
	})
}

// createOptions reads the optional properties of a new document from the
// form: its expiry. It answers the request, and reports false, when one is
// wrong.
func (h handlers) createOptions(c *gin.Context) ([]repo.DocumentOption, bool) {
	expiresAt, ok := h.requestedExpiry(c, c.PostForm("expires_in"), c.PostForm("expires_at"))
	if !ok || expiresAt == nil {
		return nil, ok
	}
	return []repo.DocumentOption{repo.WithExpiry(*expiresAt)}, true
}

// createPermission is the default sharing of a new document: the one that
// the request names, or that of the server. It answers the request, and
// reports false, when the request names a wrong one.
func (h handlers) createPermission(c *gin.Context) (repo.Role, bool) {
	raw, ok := c.GetPostForm("default_permission")
	if !ok {
		return h.deps.defaultDocPermission, true
	}
	role, valid := ParseDefaultDocPermission(raw)
	if !valid {
		badRequest(c, "default_permission must be viewer, commenter, editor or private")
	}
	return role, valid
}

// createdWithExpiry counts and logs the expiry of a new document that has
// one.
func (h handlers) createdWithExpiry(c *gin.Context, d repo.Document) {
	if d.ExpiresAt != "" {
		h.expiryChanged(c, d)
	}
}

// createDefaultGrant gives anyone permission on the new document. It returns
// nil when permission is RoleNone, and false after it answered an error.
func (h handlers) createDefaultGrant(c *gin.Context, docID string, permission repo.Role) (*defaultGrant, bool) {
	if permission == repo.RoleNone {
		return nil, true
	}
	g, err := h.deps.repository.CreateGrant(c.Request.Context(), "document", docID, auth.Principal{Type: auth.PrincipalAnyone}, permission, *current(c))
	if err != nil {
		// Rare storage fault. The document already exists at this point;
		// erroring beats returning a document that is silently less shared
		// than the effective default promised. Name the orphan so an
		// operator can find it and a retrying client's duplicate is
		// explainable.
		internalErr(c, fmt.Errorf("default grant for created document %s: %w", docID, err))
		return nil, false
	}
	incGrant("created", string(g.Role), string(g.Principal.Type), actorType(c))
	return &defaultGrant{GrantID: g.ID, Principal: defaultGrantPrincipal{Type: auth.PrincipalAnyone}, Role: g.Role}, true
}

func createDocumentErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, blob.ErrStorage):
		c.JSON(http.StatusBadGateway, errorResponse("blob_storage_failed", "could not upload HTML to blob storage", nil))
	case errors.Is(err, repo.ErrNotFound): // The folder was deleted after the role check.
		notFound(c)
	default:
		internalErr(c, err)
	}
}

// documentListResponse is the payload of GET /v1/documents.
type documentListResponse struct {
	Items []repo.Document `json:"items"`
	// HasMore reports that more documents follow this page.
	HasMore bool `json:"has_more"`
}

const (
	defaultDocumentPageSize = 25
	maxDocumentPageSize     = 100
)

// documentPage reads the limit and offset query parameters. A limit above the
// maximum gets the maximum, and has_more tells the client to ask again.
func documentPage(c *gin.Context) (repo.Page, error) {
	page := repo.Page{Limit: defaultDocumentPageSize}
	if raw := c.Query("limit"); raw != "" {
		limit, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || limit < 1 {
			return page, errors.New("limit must be a positive integer")
		}
		page.Limit = int32(min(limit, maxDocumentPageSize))
	}
	if raw := c.Query("offset"); raw != "" {
		offset, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || offset < 0 {
			return page, errors.New("offset must be zero or a positive integer")
		}
		page.Offset = int32(offset)
	}
	return page, nil
}

// ListDocuments godoc
// @Summary List documents
// @Tags documents
// @Security bearerAuth
// @Security cookieAuth
// @Produce json
// @Param q query string false "Slack-style search of titles and text: words, \"phrases\", -word, title:, from:, in:, label:, before:, after:, on:, and during:"
// @Param tz query string false "IANA time zone for date modifiers; defaults to UTC"
// @Param label query string false "Deprecated exact label filter; use q=label:<label>"
// @Param limit query int false "Page size: 25 by default, 100 at most"
// @Param offset query int false "The number of documents to skip"
// @Success 200 {object} documentListResponse
// @Router /v1/documents [get]
func (h handlers) listDocuments(c *gin.Context) {
	if !requireResolvedGroupsForAggregate(c) {
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	zone, err := time.LoadLocation(c.Query("tz"))
	if err != nil {
		badRequest(c, "invalid tz")
		return
	}
	search, err := parseDocumentSearch(q, *current(c), time.Now().In(zone))
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	page, err := documentPage(c)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	search.IncludeLabels = h.deps.labelsEnabled
	if label := strings.ToLower(strings.TrimSpace(c.Query("label"))); label != "" {
		if !h.deps.labelsEnabled {
			featureDisabled(c, "Document labels are temporarily disabled")
			return
		}
		if !labelPattern.MatchString(label) {
			badRequest(c, "invalid label")
			return
		}
		search.Labels = append(search.Labels, label)
	}
	if q != "" || len(search.Labels) > 0 {
		includeOrgWide := h.deps.deployment == DeploymentOrg
		items, more, err := h.deps.repository.SearchDocuments(c.Request.Context(), *current(c), search, includeOrgWide, page)
		if err != nil {
			internalErr(c, err)
			return
		}
		h.hideUnseenParentFolders(c, items)
		// Search hits are the same documents as the plain listing, so they
		// carry the same approval status rather than losing it mid-query.
		h.annotateApprovalSummaries(c, items)
		c.JSON(http.StatusOK, documentListResponse{Items: items, HasMore: more})
		return
	}
	items, more, err := h.deps.repository.ListDocuments(c.Request.Context(), *current(c), page, h.deps.labelsEnabled)
	if err != nil {
		internalErr(c, err)
		return
	}
	h.annotateApprovalSummaries(c, items)
	c.JSON(http.StatusOK, documentListResponse{Items: items, HasMore: more})
}

// hideUnseenParentFolders removes the parent folder of a search result when
// the caller cannot view that folder, as getDocument does. A failed lookup
// also removes it, because the folder is decorative.
func (h handlers) hideUnseenParentFolders(c *gin.Context, docs []repo.Document) {
	seen := map[string]bool{}
	for i, d := range docs {
		if d.ParentFolder == nil {
			continue
		}
		id := d.ParentFolder.ID
		if _, ok := seen[id]; !ok {
			role, err := h.deps.repository.RoleForFolder(c.Request.Context(), *current(c), id)
			seen[id] = err == nil && atLeast(role, repo.RoleViewer)
		}
		if !seen[id] {
			docs[i].ParentFolder = nil
		}
	}
}

// GetDocument godoc
// @Summary Get document
// @Tags documents
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Success 200 {object} repo.Document
// @Router /v1/documents/{id} [get]
func (h handlers) getDocument(c *gin.Context) {
	d, err := h.deps.repository.GetDocument(c.Request.Context(), c.Param("id"))
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			notFound(c)
			return
		}
		internalErr(c, err)
		return
	}
	role, err := h.deps.repository.RoleForDocument(c.Request.Context(), *current(c), d.ID)
	if err != nil {
		internalErr(c, err)
		return
	}
	if !atLeast(role, repo.RoleViewer) {
		denyDocRole(c, repo.RoleViewer)
		return
	}
	p := current(c)
	// The workspace lists documents that a signed-in principal opened.
	if p.Type != auth.PrincipalAnonymous && (p.Type != d.Owner.Type || p.ID != d.Owner.ID) {
		_ = h.deps.repository.RecordDocumentOpened(c.Request.Context(), d.ID, *p)
	}
	// The document view offers Move only to those who can move the document.
	// A failed lookup offers no Move, and the move itself checks again.
	d.CanMove, _ = h.canMoveDoc(c, d, role)
	// Show parent folder in breadcrumb only if viewer has access to it. The
	// breadcrumb is decorative, so a failed role lookup omits it rather than
	// failing the whole request.
	if d.ParentFolderID != "" {
		if r, err := h.deps.repository.RoleForFolder(c.Request.Context(), *p, d.ParentFolderID); err == nil && atLeast(r, repo.RoleViewer) {
			f, err := h.deps.repository.GetFolder(c.Request.Context(), d.ParentFolderID)
			if err == nil {
				d.ParentFolder = &repo.FolderBreadcrumb{ID: f.ID, Title: f.Title}
			}
		}
	}
	if h.deps.labelsEnabled {
		d.Labels, _ = h.deps.repository.ListDocumentLabels(c.Request.Context(), d.ID)
	}
	docs := []repo.Document{d}
	h.annotateApprovalSummaries(c, docs)
	c.JSON(http.StatusOK, docs[0])
}

// patchDocumentRequest is the body of PATCH /v1/documents/{id}. A field that
// is not in the body stays as it is.
type patchDocumentRequest struct {
	Title string `json:"title"`
	// ExpiresIn deletes the document after this period from now: a whole
	// number and min, h, d, w or mo.
	ExpiresIn string `json:"expires_in"`
	// ExpiresAt deletes the document after this RFC 3339 time. A null
	// removes the expiry, and the document is kept.
	ExpiresAt expiry.Text `json:"expires_at" swaggertype:"string" extensions:"x-nullable"`
}

// PatchDocument godoc
// @Summary Update document
// @Description Changes the title, the expiry, or both. A document with an expiry is deleted after it. Only the owner renames the document, gives it an expiry, makes the expiry sooner, or removes it. An editor can move an expiry to a later time, 3 times for a document after its owner set it; expiry_editor_changes_left tells how many are left.
// @Tags documents
// @Security bearerAuth
// @Security cookieAuth
// @Accept json
// @Param id path string true "Document ID"
// @Param body body patchDocumentRequest true "The fields to change. Give expires_in or expires_at, not both."
// @Success 200 {object} repo.Document
// @Router /v1/documents/{id} [patch]
func (h handlers) patchDocument(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleEditor) {
		return
	}
	role, err := h.deps.repository.RoleForDocument(c.Request.Context(), *current(c), c.Param("id"))
	if err != nil {
		internalErr(c, err)
		return
	}
	owner := atLeast(role, repo.RoleOwner)
	var in patchDocumentRequest
	if !requireJSON(c) {
		return
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	change, ok := h.documentChange(c, in)
	if !ok {
		return
	}
	// An editor cannot delete the document, and a sooner expiry is a delete.
	// The owner decided that the document goes, so an editor does not remove
	// the expiry either. An editor moves an expiry later, and nothing else.
	if !owner {
		if change.Title != nil {
			denyDocRole(c, repo.RoleOwner)
			return
		}
		change.OnlyLater = true
	}
	d, err := h.deps.repository.ChangeDocument(c.Request.Context(), c.Param("id"), change)
	if errors.Is(err, repo.ErrNotFound) { // The document was deleted after the role check.
		notFound(c)
		return
	}
	if errors.Is(err, repo.ErrExpiryNotLater) {
		forbidden(c, expiryOwnerOnly)
		return
	}
	if errors.Is(err, repo.ErrExpiryChangesUsed) {
		forbidden(c, expiryChangesUsed)
		return
	}
	if err != nil {
		internalErr(c, err)
		return
	}
	if change.ExpiresAt != nil {
		h.expiryChanged(c, d)
	}
	h.announce(c, repo.DocumentEventDocument)
	c.JSON(http.StatusOK, d)
}

// documentChange reads the change that a PATCH body asks for. It checks all
// fields before the caller writes one, so that a wrong expiry does not leave
// a new title. It answers the request, and reports false, when the body is
// wrong.
func (h handlers) documentChange(c *gin.Context, in patchDocumentRequest) (repo.DocumentChange, bool) {
	var change repo.DocumentChange
	if in.Title != "" {
		change.Title = &in.Title
	}
	at, changed, err := expiry.Change(time.Now(), in.ExpiresIn, in.ExpiresAt)
	switch {
	case err != nil:
		expiryErr(c, err)
		return change, false
	// A person can still remove an expiry when the server deletes no
	// expired document.
	case changed && !at.IsZero() && !h.deps.documentExpiryEnabled:
		featureDisabled(c, expiryDisabled)
		return change, false
	case changed:
		change.ExpiresAt = &at
	case change.Title == nil:
		badRequest(c, "nothing to update; provide a title, expires_in or expires_at")
		return change, false
	}
	return change, true
}

// requestedExpiry reads the expiry time that a create asks for, from a
// period or a time. It returns nil when the request asks for none. It
// answers the request, and reports false, when the value is wrong or the
// server deletes no expired document.
func (h handlers) requestedExpiry(c *gin.Context, expiresIn, expiresAt string) (*time.Time, bool) {
	at, set, err := expiry.Resolve(time.Now(), expiresIn, expiresAt)
	switch {
	case err != nil:
		expiryErr(c, err)
		return nil, false
	case !set:
		return nil, true
	case !h.deps.documentExpiryEnabled:
		featureDisabled(c, expiryDisabled)
		return nil, false
	}
	return &at, true
}

const expiryDisabled = "Document expiry is turned off on this server"

// expiryChangesUsed answers an editor after the changes of the editors.
var expiryChangesUsed = fmt.Sprintf("Editors changed the expiry of this document %d times, which is the most that they can. Ask the owner to change it", repo.MaxExpiryEditorChanges)

// expiryOwnerOnly answers an editor who asked for a sooner delete.
const expiryOwnerOnly = "Only the owner can give this document an expiry, make it sooner, or remove it. An editor can move the expiry later"

// expiryErr answers a request whose expiry the expiry package refused. An
// *expiry.Error has a text for the caller.
func expiryErr(c *gin.Context, err error) {
	var wrong *expiry.Error
	if errors.As(err, &wrong) {
		badRequest(c, wrong.Error())
		return
	}
	internalErr(c, err)
}

// expiryChanged counts and logs a change of the expiry of a document. An
// expiry is a delete at a later time, so the log tells who asked for it and
// when. The line holds IDs only: no title, no name and no email.
func (h handlers) expiryChanged(c *gin.Context, d repo.Document) {
	event := "expiry_set"
	if d.ExpiresAt == "" {
		event = "expiry_removed"
	}
	incDocument(event, actorType(c))
	requestLogger(c).Info("document expiry changed",
		slog.String("document_id", d.ID),
		slog.String("actor_type", actorType(c)),
		slog.String("actor_id", current(c).ID),
		slog.String("expires_at", d.ExpiresAt))
}

// DeleteDocument godoc
// @Summary Delete document
// @Tags documents
// @Security bearerAuth
// @Security cookieAuth
// @Param id path string true "Document ID"
// @Success 204
// @Router /v1/documents/{id} [delete]
func (h handlers) deleteDocument(c *gin.Context) {
	if !h.needDocRole(c, c.Param("id"), repo.RoleOwner) {
		return
	}
	if err := h.deps.repository.DeleteDocument(c.Request.Context(), c.Param("id")); err != nil {
		internalErr(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// uploadFormat returns the format of the source of an upload: the format
// field, or else the format of the name of the file.
func uploadFormat(c *gin.Context) (render.Format, bool) {
	if name := c.PostForm("format"); name != "" {
		return render.ParseFormat(name)
	}
	file, err := c.FormFile("file")
	if err != nil {
		return render.HTML, true
	}
	format, _ := render.FormatOfFile(file.Filename)
	return format, true
}
