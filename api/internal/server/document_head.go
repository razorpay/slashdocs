package server

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/notifications"
	"github.com/razorpay/slashdocs/api/internal/repo"
)

// pageHeadTemplate replaces the generic <title> of the web app shell, so that
// browser tabs and link previews name the page before the app loads.
// html/template escapes each value for its context.
var pageHeadTemplate = template.Must(template.New("page head").Parse(`<title>{{if .Document}}{{.Title}} · {{end}}{{.SiteName}}</title>
    <meta name="description" content="{{.Description}}" />
    <meta property="og:site_name" content="{{.SiteName}}" />
    <meta property="og:type" content="{{if .Document}}article{{else}}website{{end}}" />
    <meta property="og:title" content="{{.Title}}" />
    <meta property="og:description" content="{{.Description}}" />
{{- if .URL}}
    <meta property="og:url" content="{{.URL}}" />
{{- end}}
{{- if .Image}}
    <meta property="og:image" content="{{.Image}}" />
    <meta property="og:image:width" content="1200" />
    <meta property="og:image:height" content="630" />
    <meta name="twitter:card" content="summary_large_image" />
{{- else}}
    <meta name="twitter:card" content="summary" />
{{- end}}`))

type pageHead struct {
	Title, Description, URL string
	// SiteName is the product name: "slashdocs" or the deployment's brand.
	SiteName string
	// Image is the absolute URL of the link preview image. Link previews need
	// an absolute URL, so there is none without an app origin.
	Image string
	// Document is true when the head describes a document the caller may read.
	Document bool
}

// appHead is the head of every page that is not a document page.
func appHead(brand Brand) pageHead {
	return pageHead{Title: brand.ProductName(), Description: brand.ProductDescription(), SiteName: brand.ProductName()}
}

// lockedDocumentHead is the head of a document page for a caller who may not
// read the document. It says the same as the neutral Slack card.
func lockedDocumentHead(siteName string) pageHead {
	return pageHead{Title: siteName + " document", Description: "Sign in to see if you have access", SiteName: siteName}
}

// linkPreviewImage is the path of the slashdocs link preview image in the web
// app build. A brand can replace it (Brand.linkPreviewURL).
const linkPreviewImage = "/link-preview.png"

func (p pageHead) render(ctx context.Context) []byte {
	var b bytes.Buffer
	if err := pageHeadTemplate.Execute(&b, p); err != nil {
		slog.WarnContext(ctx, "page head render failed", slog.Any("error", err))
		return []byte(shellTitle)
	}
	return b.Bytes()
}

// documentHeadTimeout bounds the lookups behind the head of a document page,
// so that a slow database or group directory delays the page by at most this
// much. The page then loads as it does for a caller who may not read the
// document.
const documentHeadTimeout = time.Second

// documentHead returns the head of a document page, or lockedDocumentHead when
// the caller may not read the document or a lookup fails. Unlike
// GET /v1/documents/:id, it adds nothing to the reader's workspace and
// refreshes no group memberships.
func (h handlers) documentHead(r *http.Request, documentID string) pageHead {
	ctx, cancel := context.WithTimeout(r.Context(), documentHeadTimeout)
	defer cancel()
	head, err := h.documentHeadData(r.WithContext(ctx), documentID)
	if err != nil {
		slog.WarnContext(ctx, "document head lookup failed", slog.String("document_id", documentID), slog.Any("error", err))
	}
	if head == nil {
		return lockedDocumentHead(h.deps.brand.ProductName())
	}
	return *head
}

// documentHeadData authorizes the caller as GET /v1/documents/:id does, except
// that Google Group memberships come only from the cache, and returns what the
// head shows. It returns nil data and no error when the caller may not read
// the document. Without fresh cached memberships, the principal has no groups,
// so access through a group gives no head but other access still does.
func (h handlers) documentHeadData(r *http.Request, documentID string) (*pageHead, error) {
	ctx := r.Context()
	p, err := h.deps.readerAuthenticator().Authenticate(r)
	if errors.Is(err, auth.ErrUnauthorized) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if h.deps.googleGroupResolver != nil {
		p = h.deps.googleGroupResolver.ResolveCached(ctx, p)
	}
	role, err := h.deps.repository.RoleForDocument(ctx, *p, documentID)
	if err != nil {
		return nil, err
	}
	if !atLeast(role, repo.RoleViewer) {
		return nil, nil
	}
	d, err := h.deps.repository.GetDocument(ctx, documentID)
	if err != nil {
		return nil, err
	}
	preview, err := h.deps.repository.VersionPreview(ctx, d.CurrentVersionID)
	if err != nil {
		return nil, err
	}
	data := &pageHead{Title: d.Title, Description: documentDescription(d, preview), SiteName: h.deps.brand.ProductName(), Document: true}
	if h.deps.appOrigin != "" {
		data.URL = notifications.DocumentURL(h.deps.appOrigin, d.ID)
	}
	return data, nil
}

// documentDescription describes a document in a link preview: a summary of
// its text, or who owns it and when it changed if it has no indexed text yet.
func documentDescription(d repo.Document, preview repo.VersionPreview) string {
	if summary := notifications.DocumentSummary(d.Title, preview.Text); summary != "" {
		return summary
	}
	var parts []string
	if d.Owner.Name != "" {
		parts = append(parts, "By "+d.Owner.Name)
	}
	if !preview.CreatedAt.IsZero() {
		parts = append(parts, "Updated "+preview.CreatedAt.UTC().Format("2 Jan 2006"))
	}
	return strings.Join(parts, " · ")
}
