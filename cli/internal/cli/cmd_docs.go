package cli

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/razorpay/slashdocs/internal/expiry"
	docrender "github.com/razorpay/slashdocs/internal/render"
	"github.com/razorpay/slashdocs/internal/textedit"
)

// defaultDocPermissionEnv is the CLI-side per-user override for the sharing
// default applied when a document is created. The server does the granting;
// the CLI only forwards the preference.
const defaultDocPermissionEnv = "SLASHDOCS_DEFAULT_DOC_PERMISSION"

func docsCmd(g *globals, out io.Writer) *cobra.Command {
	c := &cobra.Command{Use: "docs", Short: "Manage documents"}
	del := mutate(g, out, "delete <doc_id>", "Delete a document", "DELETE", "/v1/documents/%s", 1, func(a []string) string { return "Deleted document " + a[0] + "." })
	c.AddCommand(
		documentListCmd(g, out),
		documentRequestAccessCmd(g, out),
		notificationsCmd(g, out, true),
		documentHeadingsCmd(g, out),
		documentLinkCmd(g, out),
		documentCreateCmd(g, out),
		simplePath(g, out, "show <doc_id>", "GET", "/v1/documents/%s"),
		documentUpdateCmd(g, out),
		del,
		documentMoveCmd(g, out),
		pullCmd(g, out),
		docsPushCmd(g, out),
		docsEditCmd(g, out),
		versionsCmd(g, out),
		commentsCmd(g, out),
		waitCmd(g, out),
		documentLabelsCmd(g, out),
		grantsCmd(g, out),
		approversCmd(g, out),
		approvalsCmd(g, out),
		decisionCmd(g, out, "approve", "Approve a document version", "approved", "Approved"),
		decisionCmd(g, out, "reject", "Reject a document version", "rejected", "Rejected"),
		revokeApprovalCmd(g, out),
	)
	return c
}

func documentRequestAccessCmd(g *globals, out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "request-access <doc_id>",
		Short: "Ask the document owner for access",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return action(g, out, func(c *Client) ([]byte, error) {
				return c.doJSON("POST", apiPath("/v1/documents/%s/access-requests", args[0]), map[string]any{})
			}, func(map[string]any) string { return "Access request sent for " + args[0] + "." })
		},
	}
}

func documentListCmd(g *globals, out io.Writer) *cobra.Command {
	var query string
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "list [query]",
		Short: "List or search documents",
		Long: "List documents, or search with the same Slack-style language as the web application.\n\n" +
			"Every word must appear in the title or the text. Documents with the words in the title come first, then the latest.\n" +
			"Modifiers narrow the results:\n" +
			"  \"exact phrase\"       Match the words together\n" +
			"  -word                Exclude documents that contain the word\n" +
			"  title:<word>         Match the word in the title only (title:\"a phrase\" for a phrase)\n" +
			"  from:<person>        The owner: an email, the name before the @, or me\n" +
			"  in:<folder>          A folder, or any folder above the document\n" +
			"  label:<a,b>          Require every label\n" +
			"  before:<date>        Updated before the date\n" +
			"  after:<date>         Updated after the date\n" +
			"  on:<date>            Updated on the date (during: is the same)\n\n" +
			"A date is a day (25-09-26, 5 september, monday, today, 3 days ago), a week,\n" +
			"a month, or a year (last week, september, this year, 2026), or last 7 days.\n" +
			"Dates use UTC. Repeat from: or in: to match any value.\n" +
			"Quote the whole query when it contains spaces.\n\n" +
			"Search reads the first 256 KiB of the text of a document (about 40,000 words).\n" +
			"An exact phrase matches in the first 16,383 words only.\n\n" +
			"A list shows 25 documents. Use --limit for up to 100, and --offset to see the next documents.\n\n" +
			"With --local, the query finds each word in the title or the path of a document, and modifiers are not available.",
		Example: "  slashdocs docs list 'incident from:alice@example.com label:api,review in:\"Product Specs\"'\n" +
			"  slashdocs docs list 'title:\"rollout plan\"'\n" +
			"  slashdocs docs list --query 'rollout -draft from:me after:last week'",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && cmd.Flags().Changed("query") {
				return usageError{errors.New("pass the query either as an argument or with --query, not both")}
			}
			if len(args) == 1 {
				query = args[0]
			}
			params := url.Values{}
			if strings.TrimSpace(query) != "" {
				params.Set("q", query)
			}
			if limit > 0 {
				params.Set("limit", strconv.Itoa(limit))
			}
			if offset > 0 {
				params.Set("offset", strconv.Itoa(offset))
			}
			path := "/v1/documents"
			if len(params) > 0 {
				path += "?" + params.Encode()
			}
			c, err := client(g)
			if err != nil {
				return err
			}
			b, err := c.do("GET", path, nil, "")
			if err != nil {
				return err
			}
			if err := render(out, g, b); err != nil {
				return err
			}
			return renderMoreDocuments(out, g, b, offset)
		},
	}
	cmd.Flags().StringVar(&query, "query", "", "search query")
	cmd.Flags().IntVar(&limit, "limit", 0, "the number of documents to show, up to 100 (default 25)")
	cmd.Flags().IntVar(&offset, "offset", 0, "the number of documents to skip")
	return cmd
}

// renderMoreDocuments tells a person how to see the next page of a list. JSON
// output has has_more instead.
func renderMoreDocuments(out io.Writer, g *globals, b []byte, offset int) error {
	var page struct {
		Items   []json.RawMessage `json:"items"`
		HasMore bool              `json:"has_more"`
	}
	if g.json || json.Unmarshal(b, &page) != nil || !page.HasMore {
		return nil
	}
	return message(out, g, fmt.Sprintf("More documents follow. Use --offset %d to see them.", offset+len(page.Items)))
}

func documentLabelsCmd(g *globals, out io.Writer) *cobra.Command {
	root := &cobra.Command{Use: "labels", Short: "Manage document labels"}
	root.AddCommand(
		simplePath(g, out, "list <doc_id>", "GET", "/v1/documents/%s/labels"),
		documentLabelsSetCmd(g, out),
		documentLabelsClearCmd(g, out),
	)
	return root
}

func documentLabelsSetCmd(g *globals, out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:     "set <doc_id> <label>...",
		Short:   "Replace a document's labels",
		Example: "  slashdocs docs labels set doc_… api review-ready\n  slashdocs docs labels set doc_… api,review-ready",
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			labels, err := normalizedLabelArgs(args[1:])
			if err != nil {
				return usageError{err}
			}
			return action(g, out, func(c *Client) ([]byte, error) {
				return c.doJSON("PUT", apiPath("/v1/documents/%s/labels", args[0]), map[string]any{"labels": labels})
			}, func(map[string]any) string {
				return fmt.Sprintf("Set labels on %s: %s.", args[0], strings.Join(labels, ", "))
			})
		},
	}
}

func documentLabelsClearCmd(g *globals, out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "clear <doc_id>",
		Short: "Remove every label from a document",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return action(g, out, func(c *Client) ([]byte, error) {
				return c.doJSON("PUT", apiPath("/v1/documents/%s/labels", args[0]), map[string]any{"labels": []string{}})
			}, func(map[string]any) string { return "Cleared labels from " + args[0] + "." })
		},
	}
}

func normalizedLabelArgs(args []string) ([]string, error) {
	labels := make([]string, 0, len(args))
	seen := map[string]bool{}
	for _, raw := range args {
		for _, value := range strings.Split(raw, ",") {
			label := strings.ToLower(strings.TrimSpace(value))
			if label == "" {
				return nil, errors.New("labels cannot be empty")
			}
			if !seen[label] {
				seen[label] = true
				labels = append(labels, label)
			}
		}
	}
	return labels, nil
}

func documentCreateCmd(g *globals, out io.Writer) *cobra.Command {
	var title, folderID, format, ttl string
	var force bool
	cmd := &cobra.Command{Use: "create <file>", Short: "Create a document from an HTML, Markdown or other file", Long: "Create a document from a single self-contained HTML file, or from a file in another format: Markdown (.md), MDX (.mdx), text (.txt), CSV (.csv), TSV (.tsv), a Jupyter notebook (.ipynb), or code, such as .py. slashdocs shows a source that is not HTML as a styled page, and keeps the source as it is: pull and push it like HTML. The file extension gives the format, and --format overrides it, as for stdin.\n\nWith --folder-id, the document is in the folder from the start. Use 'slashdocs docs labels set' to label it.\n\nThe server keeps a document until its owner deletes it. With --ttl, the server deletes the document after that period, with its history and comments, and this cannot be undone. Use it for a document that is needed for a short time. " + ttlHelp + "\n\nThe sharing default for new documents is controlled by the server. Set SLASHDOCS_DEFAULT_DOC_PERMISSION to viewer, commenter, editor, or private to override it per-user; private keeps new documents private.\n\nRun 'slashdocs guidelines' for authoring rules (single-file, base64 images, reader theme).", Example: "  slashdocs docs create report.html --title 'Report'\n  slashdocs docs create notes.md --title 'Notes' --folder-id fld_123\n  cat plan.md | slashdocs docs create - --format markdown --title 'Plan'\n  slashdocs docs create notes.html --title 'Scratch' --ttl 7d", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		perm, err := defaultDocPermission()
		if err != nil {
			return err
		}
		expires, err := createTTL(cmd, ttl)
		if err != nil {
			return err
		}
		data, fn, err := readFileArg(args[0])
		if err != nil {
			return err
		}
		if err := refuseSecrets(data, force); err != nil {
			return err
		}
		if title == "" {
			title = defaultTitle(fn, format, data)
		}
		cl, err := client(g)
		if err != nil {
			return err
		}
		if err := requireExpiry(cl, expires); err != nil {
			return err
		}
		fields := map[string]string{"title": title, "folder_id": folderID, "format": format}
		setCreateOptions(fields, perm, ttl, expires, force)
		b, err := cl.multipart("/v1/documents", fields, "file", fn, data)
		if err != nil {
			return secretsRefusal(err)
		}
		var created struct {
			ID        string `json:"id"`
			VersionID string `json:"current_version_id"`
			ExpiresAt string `json:"expires_at"`
		}
		if err := json.Unmarshal(b, &created); err != nil {
			return err
		}
		if err := recordBase(g, args[0], Base{DocumentID: created.ID, VersionID: created.VersionID}); err != nil {
			return err
		}
		if err := renderCreatedDocument(out, g, cl, title, perm, b); err != nil || !expires {
			return err
		}
		return reportCreatedExpiry(out, g, created.ID, created.ExpiresAt)
	}}
	cmd.Flags().StringVar(&title, "title", "", "document title (defaults to the title of a Markdown source, or the file name)")
	cmd.Flags().StringVar(&folderID, "folder-id", "", "folder for the document (defaults to the root)")
	cmd.Flags().StringVar(&format, "format", "", "format of the file: html, markdown, mdx, text, csv, tsv, notebook, or a programming language (defaults to the format of the file extension)")
	cmd.Flags().StringVar(&ttl, "ttl", "", "delete the document after this period, such as 7d or 3mo (the default keeps it)")
	cmd.Flags().BoolVar(&force, "force", false, forceHelp)
	return cmd
}

// setCreateOptions adds the optional fields of a create request: the
// default sharing, the expiry period, and the permission to keep secrets.
func setCreateOptions(fields map[string]string, perm, ttl string, expires, force bool) {
	if perm != "" {
		fields["default_permission"] = perm
	}
	if expires {
		fields["expires_in"] = ttl
	}
	if force {
		fields["allow_secrets"] = "true"
	}
}

const (
	// ttlNever is the --ttl value that asks for no expiry.
	ttlNever = "never"
	ttlHelp  = "A period is a whole number and a unit: min, h, d, w or mo, as in 12h, 7d and 3mo. A month is 30 days."
)

// createTTL tells whether a create asks for an expiry, and makes sure that
// its --ttl is a period. A new document is kept, so never asks for nothing.
func createTTL(cmd *cobra.Command, ttl string) (bool, error) {
	if !cmd.Flags().Changed("ttl") || ttl == ttlNever {
		return false, nil
	}
	return true, checkTTL(ttl)
}

// checkTTL makes sure that a --ttl value is a period, before a request goes
// to the server.
func checkTTL(ttl string) error {
	if _, err := expiry.ParseTTL(ttl); err != nil {
		return usageError{fmt.Errorf("invalid --ttl %q: %w", ttl, err)}
	}
	return nil
}

// reportCreatedExpiry tells when the server deletes a new document that was
// created with a period. The output before it names the document.
func reportCreatedExpiry(out io.Writer, g *globals, docID, expiresAt string) error {
	if expiresAt == "" {
		return errNoExpiry(docID)
	}
	if g.json || g.quiet {
		return nil
	}
	_, err := fmt.Fprintf(out, "The server deletes it after %s. This cannot be undone.\n", expiryTime(expiresAt))
	return err
}

// requireExpiry makes sure that the server sets an expiry, before a command
// that asks for one changes something. A server of an older release does not know
// the field and takes the request without it, and an operator can turn the
// expiry off. The document would then stay for ever, while the person
// thinks that it goes. A server that does not tell, as slashdocs local, gets
// the request, and its answer is checked.
func requireExpiry(c *Client, asked bool) error {
	if !asked {
		return nil
	}
	b, err := c.do("GET", "/v1/config", nil, "")
	if err != nil {
		return nil
	}
	var config struct {
		DocumentExpiryEnabled bool `json:"document_expiry_enabled"`
	}
	if json.Unmarshal(b, &config) != nil || config.DocumentExpiryEnabled {
		return nil
	}
	return errors.New("this server does not set an expiry on documents: it is older than this CLI, or its operator turned the expiry off. The command changed nothing")
}

// errNoExpiry tells that the server answered a request for an expiry with a
// document that has none. A server of an older release does not know the
// field. The person must learn it: the document does not go as they think.
func errNoExpiry(docID string) error {
	return fmt.Errorf("the server did not set an expiry, so document %s is kept: the server is probably older than this CLI", docID)
}

// expiryTime is an expiry time of the server as a person reads it: the time
// in the time zone of this machine, and how long that is from now. The
// second part shows a wrong unit at once: 30min for a month reads "in 30
// minutes".
func expiryTime(expiresAt string) string {
	at, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return expiresAt
	}
	return at.Local().Format("2 Jan 2006 15:04 MST") + ", which is in " + expiry.In(time.Until(at))
}

// defaultTitle returns the title of a new document. HTML sends the file
// name, from which slashdocs local knows to read the <title>. Another
// format gives the title of a Markdown source, or else the file name
// without its extension.
func defaultTitle(name, format string, source []byte) string {
	f, ok := docrender.ParseFormat(format)
	if !ok {
		f, _ = docrender.FormatOfFile(name)
	}
	if f == docrender.HTML {
		return name
	}
	return cmp.Or(f.Title(source), strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
}

// defaultDocPermission reads the per-user sharing override sent with document
// creation. Empty means the server-wide default applies.
func defaultDocPermission() (string, error) {
	perm := env(defaultDocPermissionEnv)
	switch perm {
	case "", "viewer", "commenter", "editor", "private":
		return perm, nil
	default:
		return "", fmt.Errorf("invalid %s value %q: must be viewer, commenter, editor, or private", defaultDocPermissionEnv, perm)
	}
}

// defaultGrantInfo extracts the server-applied default grant from a create
// response. An empty grant id means the document stayed private.
func defaultGrantInfo(payload map[string]any) (role, grantID string) {
	dg, ok := payload["default_grant"].(map[string]any)
	if !ok {
		return "", ""
	}
	role, _ = dg["role"].(string)
	grantID, _ = dg["grant_id"].(string)
	return role, grantID
}

// renderCreatedDocument reports a document create from the server response
// alone: the server owns default sharing, so a default_grant in the payload
// is the only signal that the document was shared. requestedPermission is the
// CLI env override that was sent with the request; "private" is an explicit
// user preference, so it also suppresses the share nudge.
func renderCreatedDocument(out io.Writer, g *globals, cl *Client, title, requestedPermission string, body []byte) error {
	var payload map[string]any
	if json.Unmarshal(body, &payload) != nil {
		return render(out, g, body)
	}
	id := fmt.Sprint(value(payload, "id"))
	if id == "" || id == "<nil>" {
		if g.json {
			return render(out, g, body)
		}
		return confirm(out, g, fmt.Sprintf("Created document %q. Document URL unavailable: response did not include id.", title))
	}
	if g.quiet {
		return nil
	}
	role, grantID := defaultGrantInfo(payload)
	documentURL := browserURL(cl.Base, "/app/d/%s", id)
	if g.json {
		return renderCreatedDocumentJSON(out, g, id, requestedPermission, documentURL, role, grantID, payload)
	}
	msg := fmt.Sprintf("Created document %q (%s). Review it at %s", title, id, documentURL)
	// The URL ends the line, so the warning goes on a line of its own.
	if w, ok := payload["permission_warning"].(map[string]any); ok {
		msg += "\nWarning: " + fmt.Sprint(value(w, "message"))
	}
	if notice := securityNotice(payload); notice != "" {
		msg += "\nWarning: " + notice
	}
	if err := confirm(out, g, msg); err != nil {
		return err
	}
	if grantID != "" {
		// The confirm line must not claim "org-wide" on a public deployment,
		// where the anyone grant admits anyone with the link.
		cfg := serverConfigFor(g)
		audience := "org-wide"
		if cfg.Deployment == "public" {
			audience = "anyone with the link"
		}
		if err := confirm(out, g, fmt.Sprintf("Gave %s %s access by default.", audience, roleAccess(role))); err != nil {
			return err
		}
		_, err := fmt.Fprintln(out, defaultShareNotice(cfg, id, role, grantID))
		return err
	}
	// A document that looks like a security incident stays private: do
	// not suggest sharing it.
	if requestedPermission == "private" || securityNotice(payload) != "" {
		return nil
	}
	return printOrgWideViewerNudge(out, g, id)
}

// renderCreatedDocumentJSON augments the create payload with the URL and the
// share warning (grant applied) or nudge (org server, not explicitly private).
func renderCreatedDocumentJSON(out io.Writer, g *globals, id, requestedPermission, documentURL, role, grantID string, payload map[string]any) error {
	payload["url"] = documentURL
	if grantID != "" {
		payload["warning"] = defaultShareNotice(serverConfigFor(g), id, role, grantID)
	} else if requestedPermission != "private" && securityNotice(payload) == "" {
		if nudge := orgWideViewerNudge(g, id); nudge != "" {
			payload["message"] = nudge
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return render(out, g, encoded)
}

func documentUpdateCmd(g *globals, out io.Writer) *cobra.Command {
	var ut, ttl string
	cmd := &cobra.Command{Use: "update <doc_id>", Short: "Update document metadata", Long: "Rename a document, or set when the server deletes it. Sharing is managed separately with 'slashdocs docs grants'.\n\nWith --ttl, the server deletes the document after that period from now, with its history and comments, and this cannot be undone. --ttl never removes the expiry, and the server keeps the document. Only the owner of a document can give it an expiry, make the expiry sooner, or remove it. An editor can move an expiry to a later time, 3 times for a document. " + ttlHelp, Example: "  slashdocs docs update doc_123 --title 'New title'\n  slashdocs docs update doc_123 --ttl 7d\n  slashdocs docs update doc_123 --ttl never", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		rename, expire := cmd.Flags().Changed("title"), cmd.Flags().Changed("ttl")
		if !rename && !expire {
			return usageError{errors.New("nothing to update; pass --title or --ttl")}
		}
		body := map[string]any{}
		if rename {
			body["title"] = ut
		}
		if expire {
			if err := addTTL(body, ttl); err != nil {
				return err
			}
		}
		opts := actionOptions{}
		if rename {
			opts.after = func() error { return printOrgWideViewerNudge(out, g, args[0]) }
			opts.jsonFields = func() map[string]any {
				return map[string]any{"message": orgWideViewerNudge(g, args[0])}
			}
		}
		_, asksForExpiry := body["expires_in"]
		return action(g, out, func(c *Client) ([]byte, error) {
			if err := requireExpiry(c, asksForExpiry); err != nil {
				return nil, err
			}
			b, err := c.doJSON("PATCH", apiPath("/v1/documents/%s", args[0]), body)
			if err != nil {
				return nil, err
			}
			var updated struct {
				ExpiresAt string `json:"expires_at"`
			}
			if asksForExpiry && (json.Unmarshal(b, &updated) != nil || updated.ExpiresAt == "") {
				return nil, errNoExpiry(args[0])
			}
			return b, nil
		}, func(m map[string]any) string {
			at, _ := m["expires_at"].(string)
			return updatedDocumentText(args[0], rename, expire, at)
		}, opts)
	}}
	cmd.Flags().StringVar(&ut, "title", "", "new document title")
	cmd.Flags().StringVar(&ttl, "ttl", "", "delete the document after this period from now, such as 7d or 3mo; never keeps it")
	return cmd
}

// addTTL puts the expiry that --ttl asks for in the body of an update: a
// period, or a null for never.
func addTTL(body map[string]any, ttl string) error {
	if ttl == ttlNever {
		body["expires_at"] = nil
		return nil
	}
	if err := checkTTL(ttl); err != nil {
		return err
	}
	body["expires_in"] = ttl
	return nil
}

// updatedDocumentText tells what an update did: a rename, a change of the
// expiry, or both. expiresAt is the expiry that the document now has.
func updatedDocumentText(docID string, renamed, expiryChanged bool, expiresAt string) string {
	var lines []string
	if renamed {
		lines = append(lines, "Renamed document "+docID+".")
	}
	switch {
	case !expiryChanged:
	case expiresAt != "":
		lines = append(lines, fmt.Sprintf("The server deletes document %s after %s. This cannot be undone.", docID, expiryTime(expiresAt)))
	default:
		lines = append(lines, "Document "+docID+" has no expiry: the server keeps it.")
	}
	return strings.Join(lines, "\n")
}

func documentMoveCmd(g *globals, out io.Writer) *cobra.Command {
	var moveFolderID string
	var moveRoot bool
	cmd := &cobra.Command{Use: "move <doc_id>", Short: "Move a document to a folder or back to root", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if moveRoot {
			cl, err := client(g)
			if err != nil {
				return err
			}
			b, err := cl.do("GET", apiPath("/v1/documents/%s", args[0]), nil, "")
			if err != nil {
				return err
			}
			var doc struct {
				ParentFolderID string `json:"parent_folder_id"`
			}
			if json.Unmarshal(b, &doc) != nil || doc.ParentFolderID == "" {
				return errors.New("document is already at root")
			}
			_, err = cl.do("DELETE", apiPath("/v1/folders/%s/documents/%s", doc.ParentFolderID, args[0]), nil, "")
			if err != nil {
				return err
			}
			return confirm(out, g, "Moved "+args[0]+" to workspace root.")
		}
		return action(g, out, func(c *Client) ([]byte, error) {
			return c.doJSON("POST", apiPath("/v1/folders/%s/documents", moveFolderID), map[string]any{"document_id": args[0]})
		}, func(m map[string]any) string {
			msg := "Moved " + args[0] + " to folder " + moveFolderID + "."
			if w, ok := m["permission_warning"].(map[string]any); ok {
				msg += " Warning: " + fmt.Sprint(value(w, "message"))
			}
			return msg
		})
	}}
	cmd.Flags().StringVar(&moveFolderID, "folder-id", "", "destination folder ID")
	cmd.Flags().BoolVar(&moveRoot, "root", false, "move document to workspace root")
	cmd.MarkFlagsOneRequired("folder-id", "root")
	cmd.MarkFlagsMutuallyExclusive("folder-id", "root")
	return cmd
}

func grantsCmd(g *globals, out io.Writer) *cobra.Command {
	c := &cobra.Command{Use: "grants", Short: "Manage document grants"}
	var principal, address, group, role string
	var everyone bool
	add := &cobra.Command{
		Use:   "add <doc_id>",
		Short: "Share a doc with a person, bot, Google Group, or everyone",
		Long: "Share a doc by passing an email, bot address, or verified Google Group, or use --everyone to grant\n" +
			"access to everyone who can reach this server (anyone with the link on a\n" +
			"public deployment, or everyone in the org on an org deployment).\n\n" +
			"Examples:\n" +
			"  slashdocs docs grants add doc_… --to user@org.example --role commenter\n" +
			"  slashdocs docs grants add doc_… --to report-creator@brave.otter.bot --role editor\n" +
			"  slashdocs docs grants add doc_… --group tech-infra@org.example --role commenter\n" +
			"  slashdocs docs grants add doc_… --everyone --role viewer",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"role": role}
			var target string
			selected := 0
			for _, set := range []bool{address != "", group != "", everyone, principal != ""} {
				if set {
					selected++
				}
			}
			if selected > 1 {
				return usageError{errors.New("--group, --to, --everyone, and --principal are mutually exclusive")}
			}
			switch {
			case everyone:
				body["principal"] = map[string]any{"type": "anyone"}
				target = everyoneLabelFor(g)
			case address != "":
				body["address"] = address
				target = address
			case group != "":
				body["principal"] = map[string]any{"type": "google_group", "email": group}
				target = group
			case principal != "":
				body["principal"] = parsePrincipal(principal)
				target = principal
			default:
				return usageError{errors.New("pass --to <email-or-bot-address>, --group <email>, or --everyone")}
			}
			return action(g, out, func(c *Client) ([]byte, error) {
				return c.doJSON("POST", apiPath("/v1/documents/%s/grants", args[0]), body)
			}, func(m map[string]any) string {
				return fmt.Sprintf("Shared %s with %s as %s.", args[0], target, role)
			})
		},
	}
	add.Flags().StringVar(&address, "to", "", "email or bot address (e.g. user@org.example or report-creator@brave.otter.bot)")
	add.Flags().StringVar(&group, "group", "", "verified organization Google Group email")
	add.Flags().BoolVar(&everyone, "everyone", false, "share with everyone who can reach this server")
	add.Flags().StringVar(&principal, "principal", "", "legacy: sa:<id> or user:<email>")
	add.Flags().StringVar(&role, "role", "viewer", "viewer, commenter, or editor")
	var r string
	upd := &cobra.Command{Use: "update <doc_id> <grant_id>", Short: "Update a grant role", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		return action(g, out, func(c *Client) ([]byte, error) {
			return c.doJSON("PATCH", apiPath("/v1/documents/%s/grants/%s", args[0], args[1]), map[string]any{"role": r})
		}, func(map[string]any) string { return "Changed grant " + args[1] + " on " + args[0] + " to " + r + "." })
	}}
	upd.Flags().StringVar(&r, "role", "", "new grant role: viewer, commenter, or editor")
	_ = upd.MarkFlagRequired("role")
	revoke := mutate(g, out, "revoke <doc_id> <grant_id>", "Revoke a document grant", "DELETE", "/v1/documents/%s/grants/%s", 2, func(a []string) string { return "Revoked grant " + a[1] + " on " + a[0] + "." })
	list := simplePath(g, out, "list <doc_id>", "GET", "/v1/documents/%s/access")
	list.Short = "List effective document access"
	requests := simplePath(g, out, "requests <doc_id>", "GET", "/v1/documents/%s/access-requests")
	requests.Short = "List requests for access to a document"
	c.AddCommand(list, requests, add, upd, revoke)
	return c
}

func versionsCmd(g *globals, out io.Writer) *cobra.Command {
	c := &cobra.Command{Use: "versions", Short: "Inspect document versions"}
	list := simplePath(g, out, "list <doc_id>", "GET", "/v1/documents/%s/versions")
	c.AddCommand(
		list,
		docVersionCmd(g, out, "show", "GET", "/v1/documents/%s/versions/%s"),
		docVersionCmd(g, out, "html", "GET", "/v1/documents/%s/versions/%s/html"),
	)
	return c
}

// docVersionCmd builds a versions subcommand scoped to a document, taking
// <doc_id> <version_id> and filling a path template with two %s segments.
func docVersionCmd(g *globals, out io.Writer, use, method, tmpl string) *cobra.Command {
	return &cobra.Command{Use: use + " <doc_id> <version_id>", Short: shortFor(use), Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		return run(g, out, func(c *Client) ([]byte, error) {
			return c.do(method, apiPath(tmpl, args[0], args[1]), nil, "")
		})
	}}
}

func pullCmd(g *globals, out io.Writer) *cobra.Command {
	var ver, outp string
	cmd := &cobra.Command{Use: "pull <doc_id>", Short: "Download the source of a document version", Long: "Download the source of a document version, the current one by default: HTML, or the Markdown, CSV or other file of a document in another format. Give --out the extension of that format, such as notes.md: a push of a file of another format is refused, though code may change its language.\n\nWith --out, the CLI records the version and the seq of the source as the base of that file. A push of the file sends them, so the server keeps the edits that other people make after the pull.", Example: "  slashdocs docs pull doc_123 --out report.html\n  slashdocs docs pull doc_456 --out notes.md\n  slashdocs docs pull doc_123 --version ver_123", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		cl, err := client(g)
		if err != nil {
			return err
		}
		v := ver
		if v == "" {
			b, err := cl.do("GET", apiPath("/v1/documents/%s", args[0]), nil, "")
			if err != nil {
				return err
			}
			var m map[string]any
			if err := json.Unmarshal(b, &m); err != nil {
				return fmt.Errorf("could not parse document response: %w", err)
			}
			v = fmt.Sprint(value(m, "current_version_id"))
			if v == "" || v == "<nil>" {
				return errors.New("document response did not include current_version_id")
			}
		}
		b, header, err := cl.doResponse("GET", apiPath("/v1/documents/%s/versions/%s/html", args[0], v), nil, "")
		if err != nil {
			return err
		}
		got := Base{DocumentID: args[0], VersionID: v, Seq: header.Get(seqHeader)}
		// A base must match what the file holds, so a failed write keeps the
		// base of the last pull. A pull to stdout is the base of no file.
		if outp == "" {
			if g.json {
				err = render(out, g, b)
			} else {
				_, err = out.Write(b)
			}
			if err != nil {
				return err
			}
			err = recordBase(g, "-", got)
			if err != nil && g.json {
				// The HTML is already the one JSON value on stdout.
				return reportedError{err}
			}
			return err
		}
		if err := os.WriteFile(outp, b, pulledFilePerm); err != nil {
			return err
		}
		if err := recordBase(g, outp, got); err != nil {
			return err
		}
		return confirm(out, g, "Pulled version "+v+" of "+args[0]+" to "+outp+".")
	}}
	cmd.Flags().StringVar(&ver, "version", "", "specific version ID to pull (defaults to the current version)")
	cmd.Flags().StringVar(&outp, "out", "", "write HTML to this file instead of stdout")
	return cmd
}

// seqHeader is the response header with the seq of version HTML.
const seqHeader = "X-Slashdocs-Seq"

// recordBase saves base as the state of its document that file holds, and
// its version as the one that the person got last. file is "-" for stdin
// and stdout, which have no base.
func recordBase(g *globals, file string, base Base) error {
	if base.DocumentID == "" || base.VersionID == "" {
		return nil
	}
	name, cx, cfg, err := currentContextE(g)
	if err != nil {
		return err
	}
	cx.Pulled[base.DocumentID] = base.VersionID
	if file != "-" {
		path, err := filepath.Abs(file)
		if err != nil {
			return err
		}
		if cx.Bases == nil {
			cx.Bases = map[string]Base{}
		}
		cx.Bases[path] = base
	}
	cfg.Contexts[name] = cx
	if cfg.ActiveContext == "" && !g.local {
		cfg.ActiveContext = name
	}
	return saveConfig(cfg)
}

// baseOf returns the base of file when it holds a state of the document, or
// else no base.
func baseOf(cx *Context, doc, file string) Base {
	path, err := filepath.Abs(file)
	if base := cx.Bases[path]; err == nil && file != "-" && base.DocumentID == doc {
		return base
	}
	return Base{}
}

func docsPushCmd(g *globals, out io.Writer) *cobra.Command {
	var base, summary string
	var force bool
	cmd := &cobra.Command{Use: "push <doc_id> <file>", Short: "Upload a new document version", Long: "Upload a file as a new version of a document. Pull the document with --out first, edit that file, and push it: the push sends the base that the pull recorded.\n\nWhen other people changed other text after the base, the server merges the push with their edits, and the CLI writes the merged version into the file. When they changed the same text, the push is refused and their text stays: pull again, and make the change again. A file that equals the document makes no version.", Example: "  slashdocs docs push doc_123 report.html --base-version ver_123\n  slashdocs docs push doc_123 report.html --summary 'Address comments'", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		doc, file := args[0], args[1]
		data, fn, err := readFileArg(file)
		if err != nil {
			return err
		}
		// A pull to another file keeps the changes in this one.
		pullBeside := pullCommand(doc, latestFile(file))
		fields := map[string]string{"change_summary": summary}
		if force {
			fields["allow_secrets"] = "true"
		}
		_, cx, _ := currentContext(g)
		held := baseOf(cx, doc, file)
		named := base != ""
		if !named {
			base = held.VersionID
		}
		if base == "" {
			return fmt.Errorf("slashdocs does not know which version of %s this file holds, and a push on a guessed version can remove the text of other people. Run %s, make your change in that file, and push that file", doc, pullBeside)
		}
		fields["base_version_id"] = base
		// The seq of the file is the seq of the HTML of its base version.
		if base == held.VersionID && held.Seq != "" {
			fields["base_seq"] = held.Seq
		}
		cl, err := client(g)
		if err != nil {
			return err
		}
		b, err := cl.multipart(apiPath("/v1/documents/%s/versions", doc), fields, "file", fn, data)
		if err != nil {
			return pushRefusal(err, doc, file, base, named, fields["base_seq"] != "")
		}
		var saved pushAnswer
		if err := json.Unmarshal(b, &saved); err != nil {
			return err
		}
		pushed, err := savedVersion(b)
		if err != nil {
			return err
		}
		// The server saved the push together with the edits of other people,
		// so the saved version is not the file. The file must be the base of
		// the next push: else that push takes out their edits.
		now := data
		if saved.Rebased {
			now = writeSavedVersion(cl, doc, saved.ID, file, data)
		}
		// The answer is the base of the file only when the file is its
		// content. The answer for a file that changes nothing has the hash
		// of the file only with a version and a seq that the file holds.
		if sum := sha256.Sum256(now); now != nil && hex.EncodeToString(sum[:]) == saved.SHA256 {
			if err := recordBase(g, file, Base{DocumentID: doc, VersionID: saved.ID, Seq: saved.Seq.String()}); err != nil {
				return err
			}
		}
		return printPushedVersion(out, g, doc, cl.Base, pushed, now != nil, pullBeside)
	}}
	cmd.Flags().StringVar(&base, "base-version", "", "base version ID, in place of the one that the pull recorded (while people edit, the server refuses it)")
	cmd.Flags().StringVar(&summary, "summary", "", "change summary, one change per line")
	cmd.Flags().BoolVar(&force, "force", false, forceHelp+" that the base version does not have")
	return cmd
}

// pushRefusal gives a refused push of file to doc on base the message of the
// CLI in place of that of the server: it says what is true and names the
// command to run. A person reads only that message. The code of the error
// stays in --json and in the exit code, and its details go. named says that
// the caller named base, and seqSent that the push sent the seq of the file.
// pushRefusal returns other errors as they are.
func pushRefusal(err error, doc, file, base string, named, seqSent bool) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return err
	}
	again := fmt.Sprintf(" Run %s to get the document as it is now, then make your change again.", pullCommand(doc, file))
	text, _ := apiErr.Details["text"].(string)
	// The text is of a document, and goes to a terminal.
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	switch {
	case apiErr.Code == "secrets_detected":
		return secretsRefusal(err)
	case apiErr.Code == "version_conflict" && text != "":
		apiErr.Message = `Other people changed the same text, in "` + text + `", and their text stays.` + again
	case apiErr.Code == "version_conflict":
		apiErr.Message = "Other people changed the same text, and their text stays." + again
	case apiErr.Code == "base_version_not_found":
		apiErr.Message = base + " is not a version of this document." + again
	case apiErr.Code == "stale" && !seqSent:
		// The server does not know which state of the open version the
		// file holds: the caller named the version, or an older CLI pulled
		// the file and recorded no seq.
		push := "push that file"
		if named {
			push += " without --base-version"
		}
		apiErr.Message = fmt.Sprintf("People are editing this document, and slashdocs does not know which state of it this file holds. Run %s, make your change in that file, and %s.", pullCommand(doc, latestFile(file)), push)
	case apiErr.Code == "stale":
		apiErr.Message = "This document changed after your pull." + again
	default:
		return err
	}
	apiErr.Details = nil
	return plainError{apiErr}
}

// pushAnswer is what a push reads of the answer of the server. The output
// shows all of the answer (savedVersion).
type pushAnswer struct {
	ID      string      `json:"id"`
	Seq     json.Number `json:"seq"`
	SHA256  string      `json:"sha256"`
	Rebased bool        `json:"rebased"`
}

// savedVersion reads the answer of a write that saves a version. A number
// stays as the server wrote it.
func savedVersion(b []byte) (map[string]any, error) {
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return m, d.Decode(&m)
}

// pullCommand is the command that writes the document as it is now to the
// file of a push.
func pullCommand(doc, file string) string {
	if file == "-" {
		file = "<file>"
	} else if strings.ContainsFunc(file, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("/._-+:@%,=~", r)
	}) {
		// A shell splits or expands the path without quotes.
		file = "'" + strings.ReplaceAll(file, "'", `'\''`) + "'"
	}
	return fmt.Sprintf("slashdocs docs pull %s --out %s", doc, file)
}

// plainError is an API error that a person reads as its message only.
type plainError struct{ *APIError }

func (e plainError) Error() string { return e.Message }
func (e plainError) Unwrap() error { return e.APIError }

// latestFile is a path beside file for the document as it is now: report.html
// gives report.latest.html.
func latestFile(file string) string {
	if file == "-" {
		return file
	}
	ext := filepath.Ext(file)
	return strings.TrimSuffix(file, ext) + ".latest" + ext
}

// writeSavedVersion writes the HTML of the saved version over the pushed
// file, and returns it, or nil when the file does not have it. It does not
// write when the file is not the data that the push sent: the file changed
// during the push, or the data came from stdin. It also returns nil when it
// cannot read the saved version or write the file. The push is saved all
// the same, so none of these is an error: the author learns how to get the
// saved version.
func writeSavedVersion(cl *Client, doc, version, file string, pushed []byte) []byte {
	if file == "-" {
		return nil
	}
	saved, err := cl.do("GET", apiPath("/v1/documents/%s/versions/%s/html", doc, version), nil, "")
	if err != nil {
		return nil
	}
	//nolint:gosec // G304: file is the explicit document path supplied by the CLI user.
	if now, err := os.ReadFile(file); err != nil || !bytes.Equal(now, pushed) {
		return nil
	}
	// The file exists, so it keeps its mode.
	if os.WriteFile(file, saved, pulledFilePerm) != nil {
		return nil
	}
	return saved
}

func docsEditCmd(g *globals, out io.Writer) *cobra.Command {
	var olds, news []string
	var editsFile, summary string
	var all, force bool
	cmd := &cobra.Command{
		Use:   "edit <doc_id>",
		Short: "Replace text in a document without uploading it again",
		Long: `Replace exact text in the HTML of a document. The server applies the edits
and saves the result as a new version, so only the changed text is sent and
everything else stays byte-for-byte the same.

Each --old must occur exactly once in the current HTML; include surrounding
text to make it unique, or pass --all to replace every occurrence. Pair each
--old with a --new, in order, or pass --edits with a JSON list of
{"old_string", "new_string", "replace_all"} objects. Edits apply in order, and
if one does not match, nothing is saved.

The edits apply to the document as it is now, even when someone else changed
another part of it since you read it.`,
		Example: `  slashdocs docs edit doc_123 --old 'TTL of 10 minutes' --new 'TTL of 5 minutes'
  slashdocs docs edit doc_123 --all --old 'Cache design' --new 'Cache plan'
  slashdocs docs edit doc_123 --edits edits.json --summary 'Shorten cache TTLs'`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			edits, err := editArgs(olds, news, all, editsFile)
			if err != nil {
				return err
			}
			payload := map[string]any{"edits": edits}
			if force {
				payload["allow_secrets"] = true
			}
			if summary != "" {
				payload["change_summary"] = summary
			}
			cl, err := client(g)
			if err != nil {
				return err
			}
			b, err := cl.doJSON("POST", apiPath("/v1/documents/%s/edits", args[0]), payload)
			var apiErr *APIError
			if errors.As(err, &apiErr) && apiErr.Code == "edit_failed" {
				apiErr.Message = strings.Replace(apiErr.Message, "set replace_all", "pass --all", 1)
			}
			if err != nil {
				return secretsRefusal(err)
			}
			saved, err := savedVersion(b)
			if err != nil {
				return err
			}
			// The base of each file stays as it was: a later push of a
			// pulled file must not overwrite these edits without a conflict.
			return printSavedVersion(out, g, args[0], cl.Base, saved, "")
		},
	}
	cmd.Flags().StringArrayVar(&olds, "old", nil, "exact text to replace; repeat with --new for several edits")
	cmd.Flags().StringArrayVar(&news, "new", nil, "replacement for the --old at the same position")
	cmd.Flags().BoolVar(&all, "all", false, "replace every occurrence of each --old, not just one")
	cmd.Flags().StringVar(&editsFile, "edits", "", `JSON file of [{"old_string": ..., "new_string": ..., "replace_all": false}], or - for stdin`)
	cmd.Flags().StringVar(&summary, "summary", "", "change summary, one change per line (defaults to one line per edit)")
	cmd.Flags().BoolVar(&force, "force", false, forceHelp+" that the edits add")
	return cmd
}

// editArgs builds the edits from --old/--new pairs or an --edits file. all
// applies to the pairs. Each edit in the file says for itself.
func editArgs(olds, news []string, all bool, file string) ([]textedit.Edit, error) {
	if len(olds) != len(news) {
		return nil, fmt.Errorf("pass one --new for each --old (got %d --old and %d --new)", len(olds), len(news))
	}
	edits := make([]textedit.Edit, 0, len(olds))
	for i := range olds {
		edits = append(edits, textedit.Edit{OldString: olds[i], NewString: news[i], ReplaceAll: all})
	}
	if file != "" {
		b, _, err := readFileArg(file)
		if err != nil {
			return nil, err
		}
		var fromFile []textedit.Edit
		if err := json.Unmarshal(b, &fromFile); err != nil {
			return nil, fmt.Errorf("could not parse %s: want a JSON list of {\"old_string\", \"new_string\"} objects: %w", file, err)
		}
		edits = append(edits, fromFile...)
	}
	if len(edits) == 0 {
		return nil, errors.New("nothing to edit; pass --old and --new, or --edits")
	}
	return edits, nil
}

// commentPoint builds the point of a point comment from --target, --label,
// --x and --y, or returns nil when none of them is set.
func commentPoint(cmd *cobra.Command, target, label string, x, y float64) (map[string]any, error) {
	f := cmd.Flags()
	if !f.Changed("target") && !f.Changed("label") && !f.Changed("x") && !f.Changed("y") {
		return nil, nil
	}
	if target == "" || !f.Changed("x") || !f.Changed("y") {
		return nil, usageError{errors.New("a point comment needs --target, --x and --y")}
	}
	if math.Abs(x) > maxPointFraction || math.Abs(y) > maxPointFraction {
		return nil, usageError{errors.New("--x and --y must be between -1000 and 1000")}
	}
	return map[string]any{"target": target, "label": label, "x": x, "y": y}, nil
}

func commentsCmd(g *globals, out io.Writer) *cobra.Command {
	c := &cobra.Command{Use: "comments", Short: "Manage document review comments"}

	var listStatus, listVersion string
	list := &cobra.Command{Use: "list <doc_id>", Short: "List document comments", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{}
		if listStatus != "" {
			q.Set("status", listStatus)
		}
		if listVersion != "" {
			q.Set("version_id", listVersion)
		}
		path := apiPath("/v1/documents/%s/comments", args[0])
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		return run(g, out, func(c *Client) ([]byte, error) {
			return c.do("GET", path, nil, "")
		})
	}}
	list.Flags().StringVar(&listStatus, "status", "", "filter threads by status: open, resolved or all")
	list.Flags().StringVar(&listVersion, "version", "", "filter by version ID")

	var createBody, createQuote, createPrefix, createSuffix, createVersion, createTarget, createLabel string
	var createX, createY float64
	var createMentions []string
	var createBodyFile string
	create := &cobra.Command{Use: "create <doc_id>", Short: "Create a document comment", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var err error
		createBody, err = commentBody(cmd, createBody, createBodyFile)
		if err != nil {
			return err
		}
		if createBody == "" || createVersion == "" {
			return usageError{errors.New("--body (or --body-file) and --version are required")}
		}
		anchor := map[string]any{"quote": createQuote, "prefix": createPrefix, "suffix": createSuffix}
		point, err := commentPoint(cmd, createTarget, createLabel, createX, createY)
		if err != nil {
			return err
		}
		if point != nil {
			anchor["point"] = point
		} else if createQuote == "" {
			return usageError{errors.New("--quote is required, or --target with --x and --y for a point comment")}
		}
		return action(g, out, func(c *Client) ([]byte, error) {
			return mine(g, args[0])(c.commentJSON("POST", apiPath("/v1/documents/%s/comments", args[0]), map[string]any{"body": createBody, "version_id": createVersion, "anchor": anchor}, createMentions, false))
		}, func(m map[string]any) string {
			return "Added comment " + fmt.Sprint(value(m, "id")) + " on " + args[0] + "."
		})
	}}
	create.Flags().StringVar(&createBodyFile, "body-file", "", "read comment text from a file, or - for stdin")
	create.Flags().StringArrayVar(&createMentions, "mention", nil, "tag email, user:<id>, or sa:<id> (repeatable; appends tag if absent)")
	create.Flags().StringVar(&createBody, "body", "", "comment body text")
	create.Flags().StringVar(&createQuote, "quote", "", "anchor: the exact quoted text")
	create.Flags().StringVar(&createPrefix, "prefix", "", "anchor: text immediately before the quote")
	create.Flags().StringVar(&createSuffix, "suffix", "", "anchor: text immediately after the quote")
	create.Flags().StringVar(&createTarget, "target", "", "point anchor: data-slashdocs-target value or id of the element to pin on; needs --x and --y, and --quote may give the start of its text")
	create.Flags().StringVar(&createLabel, "label", "", "point anchor: a short name for the element in comment lists")
	create.Flags().Float64Var(&createX, "x", 0, "point anchor: horizontal position as a fraction of the element's box, 0 (left) to 1 (right); a value outside 0 to 1 is beside the box")
	create.Flags().Float64Var(&createY, "y", 0, "point anchor: vertical position as a fraction of the element's box, 0 (top) to 1 (bottom); a value outside 0 to 1 is above or below the box")
	create.Flags().StringVar(&createVersion, "version", "", "version ID the comment anchors to")

	var replyBody string
	var replyMentions []string
	var replyBodyFile string
	reply := &cobra.Command{Use: "reply <doc_id> <comment_id>", Short: "Create a reply in a comment thread", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		var err error
		replyBody, err = commentBody(cmd, replyBody, replyBodyFile)
		if err != nil {
			return err
		}
		if replyBody == "" {
			return usageError{errors.New("--body (or --body-file) is required")}
		}
		return action(g, out, func(c *Client) ([]byte, error) {
			return mine(g, args[0])(c.commentJSON("POST", apiPath("/v1/documents/%s/comments/%s/replies", args[0], args[1]), map[string]any{"body": replyBody}, replyMentions, false))
		}, func(m map[string]any) string {
			return "Created reply " + fmt.Sprint(value(m, "id")) + " on comment " + args[1] + "."
		})
	}}
	reply.Flags().StringVar(&replyBodyFile, "body-file", "", "read reply text from a file, or - for stdin")
	reply.Flags().StringArrayVar(&replyMentions, "mention", nil, "tag email, user:<id>, or sa:<id> (repeatable; appends tag if absent)")
	reply.Flags().StringVar(&replyBody, "body", "", "reply body text")

	c.AddCommand(list, create, reply, updateCommentCmd(g, out), deleteCommentCmd(g, out),
		resolveCmd(g, out, "resolve", "resolved"), resolveCmd(g, out, "reopen", "open"),
		reactionCmd(g, out, "react", "Add a reaction to a document comment", "PUT",
			func(a []string) string { return "Reacted " + a[2] + " on comment " + a[1] + "." }),
		reactionCmd(g, out, "unreact", "Remove your reaction from a document comment", "DELETE",
			func(a []string) string { return "Removed " + a[2] + " from comment " + a[1] + "." }))
	return c
}

func deleteCommentCmd(g *globals, out io.Writer) *cobra.Command {
	return mutate(g, out, "delete <doc_id> <comment_id>", "Delete a document comment", "DELETE", "/v1/documents/%s/comments/%s", 2, func(a []string) string { return "Deleted comment " + a[1] + "." })
}

// reactionSlugs is the server's accepted set, repeated here only so help text
// and errors are useful offline. The server remains the authority.
const reactionSlugs = "+1, -1, laugh, hooray, confused, heart, rocket, eyes, plus"

func reactionCmd(g *globals, out io.Writer, name, short, method string, msg func(args []string) string) *cobra.Command {
	cmd := mutate(g, out, name+" <doc_id> <comment_id> <emoji>", short, method, "/v1/documents/%s/comments/%s/reactions/%s", 3, msg)
	cmd.Long = short + ".\n\nReactions work on both root comments and replies.\nValid values: " + reactionSlugs + "."
	cmd.Example = "  slashdocs docs comments " + name + " doc_123 cmt_456 +1\n" +
		"  slashdocs docs comments " + name + " doc_123 cmt_456 -- -1   # -- stops flag parsing, so -1 is the emoji"
	return cmd
}

func resolveCmd(g *globals, out io.Writer, name, status string) *cobra.Command {
	short := "Resolve document comments"
	verb := "Resolved"
	if status == "open" {
		short = "Reopen document comments"
		verb = "Reopened"
	}
	return &cobra.Command{Use: name + " <doc_id> <comment_id>...", Short: short, Args: cobra.MinimumNArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		cl, err := client(g)
		if err != nil {
			return err
		}
		// Every id is tried, so one failure does not hide the result of
		// the others. With --json, the result is one list with an item for
		// each id: the comment, or the error envelope with the id.
		var items []any
		var errs []error
		for _, id := range args[1:] {
			b, err := cl.doJSON("PATCH", apiPath("/v1/documents/%s/comments/%s", args[0], id), map[string]any{"status": status})
			switch {
			case err != nil:
				err = fmt.Errorf("comment %s: %w", id, err)
				errs = append(errs, err)
				item := errorEnvelope(err)
				item["id"] = id
				items = append(items, item)
			case g.json:
				items = append(items, json.RawMessage(b))
			default:
				if err := confirm(out, g, verb+" comment "+id+"."); err != nil {
					return err
				}
			}
		}
		failed := errors.Join(errs...)
		if !g.json {
			return failed
		}
		if err := renderValue(out, g, map[string]any{"items": items}); err != nil {
			return err
		}
		if failed != nil {
			return reportedError{failed}
		}
		return nil
	}}
}

func openCmd(g *globals, out io.Writer) *cobra.Command {
	return &cobra.Command{Use: "open <doc_id>", Short: "Open a document in the browser", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c, err := client(g)
		if err != nil {
			return err
		}
		u := browserURL(c.Base, "/app/d/%s", args[0])
		if err := openBrowserErr(u); err != nil {
			return err
		}
		if env("SLASHDOCS_NO_BROWSER") != "" {
			return message(out, g, "Browser launch is disabled (SLASHDOCS_NO_BROWSER). Open this URL manually:\n"+u)
		}
		return confirm(out, g, "Opened "+args[0]+" in your browser: "+u)
	}}
}

func updateCommentCmd(g *globals, out io.Writer) *cobra.Command {
	var updateBody, updateStatus string
	var updateMentions []string
	var updateBodyFile string
	var clearMentions bool
	update := &cobra.Command{Use: "update <doc_id> <comment_id>", Short: "Update a document comment", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		var err error
		updateBody, err = commentBody(cmd, updateBody, updateBodyFile)
		if err != nil {
			return err
		}
		body := map[string]any{}
		if cmd.Flags().Changed("body") || cmd.Flags().Changed("body-file") {
			if updateBody == "" {
				return usageError{errors.New("--body cannot be empty")}
			}
			body["body"] = updateBody
		}
		if cmd.Flags().Changed("status") {
			body["status"] = updateStatus
		}
		if len(body) == 0 && !clearMentions {
			return usageError{errors.New("nothing to update; pass --body, --status, or --clear-mentions")}
		}
		return action(g, out, func(c *Client) ([]byte, error) {
			return c.commentJSON("PATCH", apiPath("/v1/documents/%s/comments/%s", args[0], args[1]), body, updateMentions, clearMentions)
		}, func(map[string]any) string { return "Updated comment " + args[1] + "." })
	}}
	update.Flags().StringVar(&updateBodyFile, "body-file", "", "read updated text from a file, or - for stdin")
	update.Flags().StringArrayVar(&updateMentions, "mention", nil, "tag email, user:<id>, or sa:<id> (requires body; replaces mention metadata)")
	update.Flags().BoolVar(&clearMentions, "clear-mentions", false, "remove all structured mentions")
	update.MarkFlagsMutuallyExclusive("mention", "clear-mentions")
	update.Flags().StringVar(&updateBody, "body", "", "new comment body text")
	update.Flags().StringVar(&updateStatus, "status", "", "new status: open or resolved")

	return update
}
