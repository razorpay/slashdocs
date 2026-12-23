package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/razorpay/slashdocs/internal/expiry"
	"github.com/razorpay/slashdocs/internal/textedit"
)

// mcpForce keeps the secrets that the server finds in a write. The model
// asks its user before it sets force.
func mcpForce() mcp.ToolOption {
	return mcp.WithBoolean("force", mcp.Description("Keep secrets, such as API keys, that the server finds in the HTML. A write with new secrets fails with secrets_detected, which names each secret by kind and line. Set force only after your user confirms that the secrets must stay."))
}

// mcpAllowSecrets adds the override to the form fields when force is set.
func mcpAllowSecrets(request mcp.CallToolRequest, fields map[string]string) map[string]string {
	if request.GetBool("force", false) {
		fields[allowSecretsField] = "true"
	}
	return fields
}

func mcpDocumentID() mcp.ToolOption {
	return mcp.WithString("document_id", mcp.Required(), mcp.Description("Document ID (doc_…)."))
}

func mcpVersionID(required bool) mcp.ToolOption {
	options := []mcp.PropertyOption{mcp.Description("Document version ID (ver_…).")}
	if required {
		options = append(options, mcp.Required())
	}
	return mcp.WithString("version_id", options...)
}

func mcpCommentID() mcp.ToolOption {
	return mcp.WithString("comment_id", mcp.Required(), mcp.Description("Comment ID (cmt_…)."))
}

func registerMCPDocumentTools(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	registerMCPDocumentCRUDTools(server, api)
	registerMCPDocumentExpiryTool(server, api)
	registerMCPDocumentMoveTool(server, api)
	registerMCPDocumentLabelTools(server, api)
	registerMCPVersionTools(server, api)
	registerMCPEditTool(server, api)
	registerMCPCommentTools(server, api)
	registerMCPPointCommentTool(server, api)
	registerMCPCommentMutationTools(server, api)
	registerMCPDocumentAccessTools(server, api)
}

func registerMCPDocumentCRUDTools(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("list_documents", readOnlyOptions(
		mcp.WithDescription("List documents visible to the caller, or search their titles and text. Documents with the words in the title come first, then the latest. The result is one page: has_more is true when more documents follow, and offset gets the next page."),
		mcp.WithString("query", mcp.Description("Optional Slack-style search of titles and text: words, \"phrases\", -word, title:, from:, in:, label:, before:, after:, on:, and during:. title:word or title:\"a phrase\" matches the title only.")),
		mcp.WithNumber("limit", mcp.Description("Optional page size: 25 by default, 100 at most.")),
		mcp.WithNumber("offset", mcp.Description("Optional number of documents to skip.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		values := url.Values{}
		if query := request.GetString("query", ""); query != "" {
			values.Set("q", query)
		}
		for _, key := range []string{"limit", "offset"} {
			if n := request.GetInt(key, 0); n > 0 {
				values.Set(key, strconv.Itoa(n))
			}
		}
		target := "/v1/documents"
		if len(values) > 0 {
			target += "?" + values.Encode()
		}
		return api.get(ctx, target, nil, api.handlers.listDocuments)
	})

	server.AddTool(mcp.NewTool("get_document", readOnlyOptions(
		mcp.WithDescription("Get document metadata, including owner, folder and current_version_id."),
		mcpDocumentID(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		return api.get(ctx, "/v1/documents/"+id, mcpParams("id", id), api.handlers.getDocument)
	})

	server.AddTool(mcp.NewTool("create_document", mutationOptions(false, false,
		mcp.WithDescription("Create a slashdocs document from complete self-contained HTML, or from a source in another format, such as Markdown, which slashdocs shows as a styled page. Returns its document and initial version IDs. The server applies its configured default sharing at create; when a default grant was applied, the result carries default_grant (grant_id, principal, role) plus a warning describing who can access the document and how to revoke the grant. With folder_id, the document is in that folder from the start, and permission_warning tells when the folder is shared. When the document looks like a security incident, the server keeps it private and security_notice says so: tell your user. A document is kept unless expires_in is set: the result then carries expires_at and expiry_warning."),
		mcp.WithString("title", mcp.Required(), mcp.Description("Human-readable document title.")),
		mcp.WithString("html", mcp.Required(), mcp.Description("The source of the document, up to 50 MiB: complete self-contained HTML, or a source in the format.")),
		mcp.WithString("format", mcp.Description("The format of the source, for good: html (the default), markdown (GitHub Flavored, with math, Mermaid and alerts), mdx, text, csv, tsv, notebook (Jupyter), or a programming language such as python, which shows as highlighted code.")),
		mcp.WithString("folder_id", mcp.Description("Optional folder ID (fld_…) for the document. Requires editor on the folder. The default is the workspace root.")),
		mcp.WithString("expires_in", mcp.Description(expiresInDescription+" Leave it out to keep the document, which is the default. Set it only when the user asks for a document that goes away by itself.")),
		mcpForce(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		title, invalid := mcpRequired(request, "title")
		if invalid != nil {
			return invalid, nil
		}
		html, invalid := mcpRequired(request, "html")
		if invalid != nil {
			return invalid, nil
		}
		fields := mcpAllowSecrets(request, map[string]string{"title": title, "folder_id": request.GetString("folder_id", ""), "format": request.GetString("format", "")})
		period, invalid := mcpPeriod(request.GetString("expires_in", ""))
		if invalid != nil {
			return invalid, nil
		}
		if period != "" {
			fields["expires_in"] = period
		}
		response, err := api.multipartResponse(ctx, "/v1/documents", fields, html, nil, api.handlers.createDocument)
		if err != nil || response.status != http.StatusCreated {
			return api.result(response, err, false)
		}
		return api.finishDocumentCreate(response)
	})

	server.AddTool(mcp.NewTool("rename_document", mutationOptions(true, true,
		mcp.WithDescription("Rename a document without changing its HTML or access grants."),
		mcpDocumentID(),
		mcp.WithString("title", mcp.Required(), mcp.Description("New document title.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		title, invalid := mcpRequired(request, "title")
		if invalid != nil {
			return invalid, nil
		}
		return api.json(ctx, http.MethodPatch, "/v1/documents/"+id, map[string]any{"title": title}, mcpParams("id", id), api.handlers.patchDocument)
	})

	server.AddTool(mcp.NewTool("delete_document", mutationOptions(true, true,
		mcp.WithDescription("Permanently delete a document and its versions."),
		mcpDocumentID(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		return api.delete(ctx, "/v1/documents/"+id, mcpParams("id", id), api.handlers.deleteDocument)
	})

}

// registerMCPDocumentExpiryTool adds the tool that sets or removes the
// expiry of a document.
func registerMCPDocumentExpiryTool(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("set_document_expiry", mutationOptions(true, false,
		mcp.WithDescription("Set or remove the time after which the server deletes a document for good, with its history and comments. Only the owner of the document can give it an expiry or make the expiry sooner; an editor can only move an expiry to a later time, 3 times for a document, and cannot remove it. A document without an expiry is kept. Call this only when the user asks for it, and tell the user the date in expires_at: the delete cannot be undone."),
		mcpDocumentID(),
		mcp.WithString("expires_in", mcp.Required(), mcp.Description(expiresInDescription+" "+mcpNever+" removes the expiry, and the document is kept.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		asked, invalid := mcpRequired(request, "expires_in")
		if invalid != nil {
			return invalid, nil
		}
		period, invalid := mcpPeriod(asked)
		if invalid != nil {
			return invalid, nil
		}
		body := map[string]any{"expires_in": period}
		if period == "" {
			body = map[string]any{"expires_at": nil}
		}
		response, err := api.jsonResponse(ctx, http.MethodPatch, "/v1/documents/"+id, body, mcpParams("id", id), api.handlers.patchDocument)
		if err != nil || response.status != http.StatusOK {
			return api.result(response, err, false)
		}
		var payload map[string]any
		if json.Unmarshal(response.body, &payload) != nil || payload == nil {
			return api.result(response, nil, false)
		}
		warnOfExpiry(payload)
		return mcp.NewToolResultJSON(payload)
	})
}

// finishDocumentCreate annotates a successful create with a warning derived
// from the server-applied default grant, so MCP callers surface the exposure
// to their users. The server's createDocument owns the granting; this only
// reads default_grant back from the response payload.
func (a mcpAPIAdapter) finishDocumentCreate(response mcpAPIResponse) (*mcp.CallToolResult, error) {
	var payload map[string]any
	if json.Unmarshal(response.body, &payload) != nil || payload == nil {
		return a.result(response, nil, false)
	}
	warnOfExpiry(payload)
	grant, _ := payload["default_grant"].(map[string]any)
	if grant == nil {
		return mcp.NewToolResultJSON(payload)
	}
	id, _ := payload["id"].(string)
	grantID, _ := grant["grant_id"].(string)
	role, _ := grant["role"].(string)
	revoke := fmt.Sprintf("To make it private, call revoke_document_grant with grant_id %s on document %s.", grantID, id)
	// Public deployments admit anyone with the link; the org wording would
	// understate the exposure there. Test-constructed servers may leave
	// deployment empty, which main.go never does for real installs; treat
	// only an explicit public deployment as public.
	if a.handlers.deps.deployment == DeploymentPublic {
		payload["warning"] = fmt.Sprintf("This document is shared by default: anyone with the link can %s. Make sure your user knows it is publicly accessible. %s", defaultGrantVerb(role), revoke)
	} else {
		org := a.handlers.deps.orgName
		if org == "" {
			org = "your org"
		}
		payload["warning"] = fmt.Sprintf("This document is shared org-wide by default: anyone at %s can %s. Make sure your user knows this document is shared org-wide. %s", org, defaultGrantVerb(role), revoke)
	}
	return mcp.NewToolResultJSON(payload)
}

// expiresInDescription tells an agent what a period is. A bare m is no unit,
// because 3m reads as three months and as three minutes.
const expiresInDescription = "The period from now after which the server deletes the document for good: a whole number and h, d, w or mo, as in 12h, 7d or 3mo. The shortest period here is 1h."

// mcpMinTTL is the shortest period that an agent can give. An agent that
// means a month and writes 30min would delete a document in half an hour,
// and its user would not see that in time. The web app and the CLI take a
// shorter period.
const mcpMinTTL = time.Hour

// mcpNever is the period that asks for no expiry.
const mcpNever = "never"

// mcpPeriod checks the period of a tool call. It returns no period for
// never and for no value: the document is kept.
func mcpPeriod(asked string) (string, *mcp.CallToolResult) {
	if asked == "" || asked == mcpNever {
		return "", nil
	}
	ttl, err := expiry.ParseTTL(asked)
	if err != nil {
		return "", mcp.NewToolResultError("expires_in: " + err.Error())
	}
	if ttl < mcpMinTTL {
		return "", mcp.NewToolResultError("expires_in: the shortest period of this tool is 1h, so that a wrong unit does not delete a document at once. The owner can set a shorter one in the web app or with the slashdocs CLI.")
	}
	return asked, nil
}

// warnOfExpiry adds a warning to the result of a tool when the document in
// payload has an expiry, so that the agent tells its user when the document
// goes. An agent does not know the time, so the warning also tells how long
// that is from now.
func warnOfExpiry(payload map[string]any) {
	text, _ := payload["expires_at"].(string)
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return
	}
	payload["expiry_warning"] = fmt.Sprintf("The server deletes this document, with its history and comments, after %s, which is in %s. This cannot be undone. Tell your user when the document goes. To keep the document, call set_document_expiry with expires_in never.", text, expiry.In(time.Until(at)))
}

// defaultGrantVerb spells out what an "anyone" grant of the given role lets
// its audience do to the document.
func defaultGrantVerb(role string) string {
	switch role {
	case "commenter":
		return "read and comment on it"
	case "editor":
		return "read, comment and edit it"
	default:
		return "read it"
	}
}

func registerMCPDocumentLabelTools(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("set_document_labels", mutationOptions(true, true,
		mcp.WithDescription("Replace all labels of a document. An empty list removes them. Requires editor on the document. Returns the labels."),
		mcpDocumentID(),
		mcp.WithArray("labels", mcp.Required(), mcp.WithStringItems(), mcp.Description("Up to 20 labels: lowercase letters, numbers, dots, underscores, or hyphens.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		labels, err := request.RequireStringSlice("labels")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return api.json(ctx, http.MethodPut, "/v1/documents/"+id+"/labels", map[string]any{"labels": labels}, mcpParams("id", id), api.handlers.replaceDocumentLabels)
	})
}

func registerMCPDocumentMoveTool(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("move_document", mutationOptions(true, true,
		mcp.WithDescription("Move a document into a folder, or move it to the workspace root. Pass exactly one of folder_id or to_root=true."),
		mcpDocumentID(),
		mcp.WithString("folder_id", mcp.Description("Destination folder ID (fld_…).")),
		mcp.WithBoolean("to_root", mcp.Description("Move the document to the workspace root.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		documentID, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		folderID := request.GetString("folder_id", "")
		toRoot := request.GetBool("to_root", false)
		if (folderID == "") == !toRoot {
			return mcp.NewToolResultError("pass exactly one of folder_id or to_root=true"), nil
		}
		if folderID != "" {
			return api.json(ctx, http.MethodPost, "/v1/folders/"+folderID+"/documents", map[string]any{"document_id": documentID}, mcpParams("id", folderID), api.handlers.moveDocToFolder)
		}
		response, err := api.call(ctx, http.MethodGet, "/v1/documents/"+documentID, "", nil, mcpParams("id", documentID), api.handlers.getDocument)
		if err != nil || response.status < 200 || response.status >= 300 {
			return api.result(response, err, false)
		}
		var document struct {
			ParentFolderID string `json:"parent_folder_id"`
		}
		if err := json.Unmarshal(response.body, &document); err != nil {
			return mcp.NewToolResultError("could not decode document metadata: " + err.Error()), nil
		}
		if document.ParentFolderID == "" {
			return mcp.NewToolResultError("document is already at the workspace root"), nil
		}
		return api.delete(ctx, "/v1/folders/"+document.ParentFolderID+"/documents/"+documentID, mcpParams("id", document.ParentFolderID, "doc_id", documentID), api.handlers.moveDocToRoot)
	})
}

func registerMCPVersionTools(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("list_document_versions", readOnlyOptions(
		mcp.WithDescription("List all versions of a document."),
		mcpDocumentID(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		return api.get(ctx, "/v1/documents/"+id+"/versions", mcpParams("id", id), api.handlers.listVersions)
	})

	server.AddTool(mcp.NewTool("get_document_version", readOnlyOptions(
		mcp.WithDescription("Get metadata for a specific document version."),
		mcpDocumentID(), mcpVersionID(true),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		version, invalid := mcpRequired(request, "version_id")
		if invalid != nil {
			return invalid, nil
		}
		return api.get(ctx, "/v1/documents/"+doc+"/versions/"+version, mcpParams("id", doc, "version_id", version), api.handlers.getVersion)
	})

	server.AddTool(mcp.NewTool("get_document_html", readOnlyOptions(
		mcp.WithDescription("Fetch the raw source of a document, in its format: HTML, or the Markdown or other source that it was created from. Omit version_id to fetch the current version. A second text gives the version_id and the seq of the HTML, which update_document needs."),
		mcpDocumentID(), mcpVersionID(false),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		version := request.GetString("version_id", "")
		if version == "" {
			response, err := api.call(ctx, http.MethodGet, "/v1/documents/"+doc, "", nil, mcpParams("id", doc), api.handlers.getDocument)
			if err != nil || response.status < 200 || response.status >= 300 {
				return api.result(response, err, false)
			}
			var metadata struct {
				CurrentVersionID string `json:"current_version_id"`
			}
			if err := json.Unmarshal(response.body, &metadata); err != nil || metadata.CurrentVersionID == "" {
				return mcp.NewToolResultError("document response did not include current_version_id"), nil
			}
			version = metadata.CurrentVersionID
		}
		return api.html(ctx, "/v1/documents/"+doc+"/versions/"+version+"/html", mcpParams("id", doc, "version_id", version), api.handlers.getVersionHTML)
	})

	server.AddTool(mcp.NewTool("update_document", mutationOptions(false, false,
		mcp.WithDescription("Publish a complete source, in the format of the document, as a new document version. A result with rebased set means that other people edited the document after your base, and the saved version has their edits and yours: fetch its HTML before you change the document again. A version_conflict error means that other people changed the same text, and their text stays: fetch the HTML again and make your change again. To change existing text, prefer edit_document: it sends only the changed strings."),
		mcpDocumentID(),
		mcp.WithString("base_version_id", mcp.Required(), mcp.Description("Version on which these edits are based.")),
		mcp.WithNumber("base_seq", mcp.Required(), mcp.Description("The seq that get_document_html gave with the HTML on which these edits are based. With it, the server keeps the text that people typed after it.")),
		mcp.WithString("html", mcp.Required(), mcp.Description("Complete replacement source, in the format of the document, up to 50 MiB.")),
		mcp.WithString("change_summary", mcp.Description("Short summary of the changes, one change per line.")),
		mcpForce(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		base, invalid := mcpRequired(request, "base_version_id")
		if invalid != nil {
			return invalid, nil
		}
		html, invalid := mcpRequired(request, "html")
		if invalid != nil {
			return invalid, nil
		}
		seq, err := request.RequireInt("base_seq")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		fields := mcpAllowSecrets(request, map[string]string{"base_version_id": base, "base_seq": strconv.Itoa(seq), "change_summary": request.GetString("change_summary", "")})
		return api.multipart(ctx, "/v1/documents/"+doc+"/versions", fields, html, mcpParams("id", doc), api.handlers.createVersion)
	})
}

func registerMCPEditTool(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("edit_document", mutationOptions(false, false,
		mcp.WithDescription(fmt.Sprintf("Change a document by exact find-and-replace on its source (HTML, or Markdown or another format) and save the result as a new version, without resending the document. Each old_string must occur exactly once in the current source: copy it from get_document_html and include enough surrounding text to make it unique, or set replace_all to replace every occurrence. Edits apply in order, each to the result of the one before. If any edit does not match, nothing is saved and the error names that edit. Up to %d edits per call. Everything outside the replaced strings stays byte-for-byte the same, so comments elsewhere stay anchored.", textedit.MaxEdits)),
		mcpDocumentID(),
		mcp.WithArray("edits", mcp.Required(), mcp.Description("Replacements to make, in order."), mcp.Items(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"old_string":  map[string]any{"type": "string", "description": "Exact HTML to replace. Must occur exactly once unless replace_all is set."},
				"new_string":  map[string]any{"type": "string", "description": "HTML to put in its place."},
				"replace_all": map[string]any{"type": "boolean", "description": "Replace every occurrence of old_string instead of requiring exactly one. Defaults to false."},
			},
			"required":             []string{"old_string", "new_string"},
			"additionalProperties": false,
		})),
		mcp.WithString("change_summary", mcp.Description("Short summary of the changes, one change per line. Defaults to one line per edit.")),
		mcpForce(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		edits, invalid := mcpEdits(request)
		if invalid != nil {
			return invalid, nil
		}
		payload := map[string]any{"edits": edits, allowSecretsField: request.GetBool("force", false)}
		if summary := request.GetString("change_summary", ""); summary != "" {
			payload["change_summary"] = summary
		}
		return api.json(ctx, http.MethodPost, "/v1/documents/"+doc+"/edits", payload, mcpParams("id", doc), api.handlers.editDocument)
	})
}

// mcpEdits reads the edits argument as a list of replacements.
func mcpEdits(request mcp.CallToolRequest) ([]textedit.Edit, *mcp.CallToolResult) {
	const shape = "edits must be a list of {old_string, new_string, replace_all} objects"
	raw, ok := request.GetArguments()["edits"]
	if !ok {
		return nil, mcp.NewToolResultError("edits is required")
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, mcp.NewToolResultError(shape)
	}
	var edits []textedit.Edit
	if err := json.Unmarshal(b, &edits); err != nil {
		return nil, mcp.NewToolResultError(shape)
	}
	if len(edits) == 0 {
		return nil, mcp.NewToolResultError("edits must contain at least one edit")
	}
	return edits, nil
}

func registerMCPCommentTools(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("list_comments", readOnlyOptions(
		mcp.WithDescription("List document comment threads, optionally filtered by status or version."),
		mcpDocumentID(),
		mcp.WithString("status", mcp.Description("Optional thread status filter. Omit it or use all to list every thread."), mcp.Enum("open", "resolved", "all")),
		mcp.WithString("version_id", mcp.Description("Optional version filter.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		values := url.Values{}
		if status := request.GetString("status", ""); status != "" {
			values.Set("status", status)
		}
		if version := request.GetString("version_id", ""); version != "" {
			values.Set("version_id", version)
		}
		target := "/v1/documents/" + doc + "/comments"
		if len(values) > 0 {
			target += "?" + values.Encode()
		}
		return api.get(ctx, target, mcpParams("id", doc), api.handlers.listComments)
	})

	server.AddTool(mcp.NewTool("create_comment", mutationOptions(false, false,
		mcp.WithDescription("Create a review comment anchored to exact text in a document version."),
		mcpDocumentID(), mcpVersionID(true),
		mcp.WithString("body", mcp.Required(), mcp.Description("Comment text.")),
		mcp.WithString("quote", mcp.Required(), mcp.Description("Exact selected text.")),
		mcp.WithString("prefix", mcp.Description("Text immediately before the quote.")),
		mcp.WithString("suffix", mcp.Description("Text immediately after the quote.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		version, invalid := mcpRequired(request, "version_id")
		if invalid != nil {
			return invalid, nil
		}
		body, invalid := mcpRequired(request, "body")
		if invalid != nil {
			return invalid, nil
		}
		quote, invalid := mcpRequired(request, "quote")
		if invalid != nil {
			return invalid, nil
		}
		payload := map[string]any{"version_id": version, "body": body, "anchor": map[string]any{
			"quote": quote, "prefix": request.GetString("prefix", ""), "suffix": request.GetString("suffix", ""),
		}}
		return api.json(ctx, http.MethodPost, "/v1/documents/"+doc+"/comments", payload, mcpParams("id", doc), api.handlers.createComment)
	})

	server.AddTool(mcp.NewTool("reply_comment", mutationOptions(false, false,
		mcp.WithDescription("Reply to an existing document comment thread."),
		mcpDocumentID(), mcpCommentID(),
		mcp.WithString("body", mcp.Required(), mcp.Description("Reply text.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, comment, body, invalid := mcpCommentArguments(request, true)
		if invalid != nil {
			return invalid, nil
		}
		return api.json(ctx, http.MethodPost, "/v1/documents/"+doc+"/comments/"+comment+"/replies", map[string]any{"body": body}, mcpParams("id", doc, "comment_id", comment), api.handlers.createCommentReply)
	})

}

// registerMCPPointCommentTool adds create_point_comment as a tool of its own,
// so the schema of create_comment, which clients cache, stays the same.
func registerMCPPointCommentTool(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("create_point_comment", mutationOptions(false, false,
		mcp.WithDescription("Create a review comment pinned to a spot on an element, such as a chart, diagram or image, in a document version."),
		mcpDocumentID(), mcpVersionID(true),
		mcp.WithString("body", mcp.Required(), mcp.Description("Comment text.")),
		mcp.WithString("target", mcp.Required(), mcp.Description("The element's data-slashdocs-target value, or else its id.")),
		mcp.WithNumber("x", mcp.Required(), mcp.Min(-maxViewFraction), mcp.Max(maxViewFraction), mcp.Description("Horizontal position as a fraction of the element's box, 0 (left) to 1 (right). A value below 0 or above 1 is a spot beside the box.")),
		mcp.WithNumber("y", mcp.Required(), mcp.Min(-maxViewFraction), mcp.Max(maxViewFraction), mcp.Description("Vertical position as a fraction of the element's box, 0 (top) to 1 (bottom). A value below 0 or above 1 is a spot above or below the box.")),
		mcp.WithString("quote", mcp.Description("The start of the element's text, which finds the element again when its target changes.")),
		mcp.WithString("label", mcp.Description("A short name for the element in comment lists, such as \"Revenue chart\".")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		version, invalid := mcpRequired(request, "version_id")
		if invalid != nil {
			return invalid, nil
		}
		body, invalid := mcpRequired(request, "body")
		if invalid != nil {
			return invalid, nil
		}
		target, invalid := mcpRequired(request, "target")
		if invalid != nil {
			return invalid, nil
		}
		x, err := request.RequireFloat("x")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		y, err := request.RequireFloat("y")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		payload := map[string]any{"version_id": version, "body": body, "anchor": map[string]any{
			"quote": request.GetString("quote", ""),
			"point": map[string]any{"target": target, "label": request.GetString("label", ""), "x": x, "y": y},
		}}
		return api.json(ctx, http.MethodPost, "/v1/documents/"+doc+"/comments", payload, mcpParams("id", doc), api.handlers.createComment)
	})
}

func registerMCPCommentMutationTools(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("update_comment", mutationOptions(true, false,
		mcp.WithDescription("Update a comment's body and/or status."),
		mcpDocumentID(), mcpCommentID(),
		mcp.WithString("body", mcp.Description("Replacement comment text.")),
		mcp.WithString("status", mcp.Description("Replacement status."), mcp.Enum("open", "resolved")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, comment, _, invalid := mcpCommentArguments(request, false)
		if invalid != nil {
			return invalid, nil
		}
		payload := map[string]any{}
		if body := request.GetString("body", ""); body != "" {
			payload["body"] = body
		}
		if status := request.GetString("status", ""); status != "" {
			payload["status"] = status
		}
		if len(payload) == 0 {
			return mcp.NewToolResultError("pass body and/or status"), nil
		}
		return api.json(ctx, http.MethodPatch, "/v1/documents/"+doc+"/comments/"+comment, payload, mcpParams("id", doc, "comment_id", comment), api.handlers.patchComment)
	})

	server.AddTool(mcp.NewTool("delete_comment", mutationOptions(true, true,
		mcp.WithDescription("Permanently delete a document comment."), mcpDocumentID(), mcpCommentID(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, comment, _, invalid := mcpCommentArguments(request, false)
		if invalid != nil {
			return invalid, nil
		}
		return api.delete(ctx, "/v1/documents/"+doc+"/comments/"+comment, mcpParams("id", doc, "comment_id", comment), api.handlers.deleteComment)
	})

	for _, definition := range []struct {
		name, status, description string
	}{
		{"resolve_comment", "resolved", "Mark a document comment thread as resolved."},
		{"reopen_comment", "open", "Reopen a resolved document comment thread."},
	} {
		server.AddTool(mcp.NewTool(definition.name, mutationOptions(true, true,
			mcp.WithDescription(definition.description), mcpDocumentID(), mcpCommentID(),
		)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			doc, comment, _, invalid := mcpCommentArguments(request, false)
			if invalid != nil {
				return invalid, nil
			}
			return api.json(ctx, http.MethodPatch, "/v1/documents/"+doc+"/comments/"+comment, map[string]any{"status": definition.status}, mcpParams("id", doc, "comment_id", comment), api.handlers.patchComment)
		})
	}

	// Both verbs are idempotent and neither destroys content, so a repeated
	// call is always safe: reacting twice leaves one reaction, and removing an
	// absent reaction succeeds.
	for _, definition := range []struct {
		name, method, description string
		handler                   gin.HandlerFunc
	}{
		{"react_comment", http.MethodPut, "Add your reaction to a document comment or reply.", api.handlers.putCommentReaction},
		{"unreact_comment", http.MethodDelete, "Remove your reaction from a document comment or reply.", api.handlers.deleteCommentReaction},
	} {
		server.AddTool(mcp.NewTool(definition.name, mutationOptions(false, true,
			mcp.WithDescription(definition.description), mcpDocumentID(), mcpCommentID(),
			mcp.WithString("emoji",
				mcp.Required(),
				mcp.Description("Reaction slug."),
				mcp.Enum("+1", "-1", "laugh", "hooray", "confused", "heart", "rocket", "eyes", "plus"),
			),
		)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			doc, comment, _, invalid := mcpCommentArguments(request, false)
			if invalid != nil {
				return invalid, nil
			}
			emoji, invalid := mcpRequired(request, "emoji")
			if invalid != nil {
				return invalid, nil
			}
			target := "/v1/documents/" + doc + "/comments/" + comment + "/reactions/" + url.PathEscape(emoji)
			params := mcpParams("id", doc, "comment_id", comment, "emoji", emoji)
			response, err := api.call(ctx, definition.method, target, "", nil, params, definition.handler)
			return api.result(response, err, false)
		})
	}
}

func mcpCommentArguments(request mcp.CallToolRequest, requireBody bool) (string, string, string, *mcp.CallToolResult) {
	doc, invalid := mcpRequired(request, "document_id")
	if invalid != nil {
		return "", "", "", invalid
	}
	comment, invalid := mcpRequired(request, "comment_id")
	if invalid != nil {
		return "", "", "", invalid
	}
	body := ""
	if requireBody {
		body, invalid = mcpRequired(request, "body")
		if invalid != nil {
			return "", "", "", invalid
		}
	}
	return doc, comment, body, nil
}

func registerMCPDocumentAccessTools(server *mcpserver.MCPServer, api mcpAPIAdapter) {
	server.AddTool(mcp.NewTool("request_document_access", mutationOptions(false, false,
		mcp.WithDescription("Ask the current document owner to grant you access. Repeated requests are coalesced."), mcpDocumentID(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		return api.json(ctx, http.MethodPost, "/v1/documents/"+doc+"/access-requests", map[string]any{}, mcpParams("id", doc), api.handlers.requestDocumentAccess)
	})

	server.AddTool(mcp.NewTool("list_document_access_requests", readOnlyOptions(
		mcp.WithDescription("List requests for access to a document, the newest first. Without the editor role, it lists only your own request. Share the document with a requester to grant access and remove the request."), mcpDocumentID(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		return api.get(ctx, "/v1/documents/"+doc+"/access-requests", mcpParams("id", doc), api.handlers.listDocumentAccessRequests)
	})

	server.AddTool(mcp.NewTool("list_document_access", readOnlyOptions(
		mcp.WithDescription("List effective access to a document and the grants that provide it."), mcpDocumentID(),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		return api.get(ctx, "/v1/documents/"+doc+"/access", mcpParams("id", doc), api.handlers.documentAccess)
	})

	server.AddTool(mcp.NewTool("share_document", mutationOptions(false, false,
		mcp.WithDescription("Grant document access to an email/bot address or to everyone. Pass exactly one of address or everyone=true."),
		mcpDocumentID(),
		mcp.WithString("address", mcp.Description("User email or bot address.")),
		mcp.WithBoolean("everyone", mcp.Description("Grant access to everyone who can reach the server.")),
		mcp.WithString("role", mcp.Description("Role to grant."), mcp.Enum("viewer", "commenter", "editor"), mcp.DefaultString("viewer")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		payload, invalid := mcpGrantPayload(request)
		if invalid != nil {
			return invalid, nil
		}
		return api.json(ctx, http.MethodPost, "/v1/documents/"+doc+"/grants", payload, mcpParams("id", doc), api.handlers.createGrant)
	})

	server.AddTool(mcp.NewTool("update_document_grant", mutationOptions(true, true,
		mcp.WithDescription("Change an existing document grant's role."),
		mcpDocumentID(),
		mcp.WithString("grant_id", mcp.Required(), mcp.Description("Grant ID.")),
		mcp.WithString("role", mcp.Required(), mcp.Enum("viewer", "commenter", "editor")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		grant, invalid := mcpRequired(request, "grant_id")
		if invalid != nil {
			return invalid, nil
		}
		role, invalid := mcpRequired(request, "role")
		if invalid != nil {
			return invalid, nil
		}
		return api.json(ctx, http.MethodPatch, "/v1/documents/"+doc+"/grants/"+grant, map[string]any{"role": role}, mcpParams("id", doc, "grant_id", grant), api.handlers.patchGrant)
	})

	server.AddTool(mcp.NewTool("revoke_document_grant", mutationOptions(true, true,
		mcp.WithDescription("Revoke an existing document grant."),
		mcpDocumentID(), mcp.WithString("grant_id", mcp.Required(), mcp.Description("Grant ID.")),
	)...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		doc, invalid := mcpRequired(request, "document_id")
		if invalid != nil {
			return invalid, nil
		}
		grant, invalid := mcpRequired(request, "grant_id")
		if invalid != nil {
			return invalid, nil
		}
		return api.delete(ctx, "/v1/documents/"+doc+"/grants/"+grant, mcpParams("id", doc, "grant_id", grant), api.handlers.deleteGrant)
	})
}

func mcpGrantPayload(request mcp.CallToolRequest) (map[string]any, *mcp.CallToolResult) {
	address := request.GetString("address", "")
	everyone := request.GetBool("everyone", false)
	if (address == "") == !everyone {
		return nil, mcp.NewToolResultError("pass exactly one of address or everyone=true")
	}
	payload := map[string]any{"role": request.GetString("role", "viewer")}
	if everyone {
		payload["principal"] = map[string]any{"type": "anyone"}
	} else {
		payload["address"] = address
	}
	return payload, nil
}
