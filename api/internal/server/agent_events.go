package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/repo"
)

const (
	mcpEventExtensionID       = "io.modelcontextprotocol/events"
	mcpEventCommentCreated    = "document.comment.created"
	mcpEventFeedback          = "document.feedback"
	mcpEventDocumentUpdated   = "document.updated"
	mcpEventsHeartbeat        = 25 * time.Second
	mcpEventsReplayLimit      = 100
	mcpMaxReplayEvents        = 1000
	mcpMaxStreamsPerPrincipal = 12
	mcpEventsCursorPrefix     = "rev:"
	mcpDefaultWatchSettleSecs = 15
	mcpMaxWatchSettleSecs     = 300
	mcpDefaultWatchTimeout    = 50
	mcpMaxWatchTimeout        = 600
	mcpFolderAccessDelay      = time.Second
	mcpAgentSessionMarker     = "mcpagent_"
)

const (
	authorFilterAny   = "any"
	authorFilterSelf  = "self"
	authorFilterOwner = "owner"
)

type nonPresenceEventsLister interface {
	ListDocumentNonPresenceEvents(ctx context.Context, documentID string, afterRevision int64, limit int32) ([]repo.DocumentKVEvent, error)
}

func (h handlers) listAgentReplayEvents(ctx context.Context, docID string, afterRevision int64, limit int32) ([]repo.DocumentKVEvent, error) {
	if lister, ok := h.deps.repository.(nonPresenceEventsLister); ok {
		return lister.ListDocumentNonPresenceEvents(ctx, docID, afterRevision, limit)
	}
	return h.deps.repository.ListDocumentKVEvents(ctx, docID, afterRevision, limit)
}

// mcpStreamLimiter caps concurrent long-lived MCP streams/watches per
// principal so one client cannot exhaust server sockets or DB listeners.
type mcpStreamLimiter struct {
	mu     sync.Mutex
	max    int
	active map[string]int
}

func newMCPStreamLimiter(maxPerPrincipal int) *mcpStreamLimiter {
	if maxPerPrincipal <= 0 {
		maxPerPrincipal = mcpMaxStreamsPerPrincipal
	}
	return &mcpStreamLimiter{max: maxPerPrincipal, active: map[string]int{}}
}

func (l *mcpStreamLimiter) acquire(p auth.Principal) (func(), bool) {
	if l == nil {
		return func() {}, true
	}
	key := string(p.Type) + ":" + p.ID
	l.mu.Lock()
	if l.active[key] >= l.max {
		l.mu.Unlock()
		return nil, false
	}
	l.active[key]++
	l.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			if l.active[key] <= 1 {
				delete(l.active, key)
			} else {
				l.active[key]--
			}
			l.mu.Unlock()
		})
	}, true
}

func isReservedMCPAgentSession(session string) bool {
	return strings.HasPrefix(session, mcpAgentSessionMarker)
}

// mcpAgentSessionPrefix binds server-generated MCP agent session IDs to the
// owning principal via HMAC-SHA256 keyed with sessionSecret so no other viewer
// can spoof Left:true or overwrite agent status across MCP, REST, SSE, or WS.
func (h handlers) mcpAgentSessionPrefix(actor auth.Principal) string {
	input := []byte("mcp-agent-session:" + string(actor.Type) + ":" + actor.ID)
	var digest []byte
	if h.deps.sessionSecret != "" {
		mac := hmac.New(sha256.New, []byte(h.deps.sessionSecret))
		_, _ = mac.Write(input)
		digest = mac.Sum(nil)
	} else {
		sum := sha256.Sum256(input)
		digest = sum[:]
	}
	return mcpAgentSessionMarker + hex.EncodeToString(digest[:8]) + "_"
}

func (h handlers) newMCPAgentSessionID(actor auth.Principal) string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return h.mcpAgentSessionPrefix(actor) + hex.EncodeToString(raw[:])
}

func (h handlers) mcpAgentSessionOwnedBy(session string, actor auth.Principal) bool {
	return presenceSessionPattern.MatchString(session) && strings.HasPrefix(session, h.mcpAgentSessionPrefix(actor))
}

// agentPresence maintains a live presence entry for an agent connected to a
// document (over MCP events/stream, subscriptions/listen, or watch_comments)
// so human readers see that their agent is listening or actively addressing a
// comment. Every write is best-effort and never blocks event delivery.
type agentPresence struct {
	h       handlers
	docID   string
	actor   auth.Principal
	session string

	mu                  sync.Mutex
	status              string
	thread              string
	version             string
	workingSince        time.Time
	lastHeartbeatEchoAt time.Time
	lastHeartbeatThread string
	left                bool
}

func newAgentPresence(h handlers, docID string, actor auth.Principal, versionID, requestedSession string) *agentPresence {
	actor = actor.NormalizeActor()
	session := requestedSession
	if !h.mcpAgentSessionOwnedBy(session, actor) {
		session = h.newMCPAgentSessionID(actor)
	}
	return &agentPresence{
		h:       h,
		docID:   docID,
		actor:   actor,
		session: session,
		status:  agentStatusWatching,
		version: versionID,
	}
}

func (p *agentPresence) Report(ctx context.Context) {
	p.mu.Lock()
	if p.left {
		p.mu.Unlock()
		return
	}
	state := presence{
		Session:     p.session,
		Version:     p.version,
		AgentStatus: p.status,
		ThreadID:    p.thread,
	}
	p.mu.Unlock()

	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), liveEventWriteTimeout)
	defer cancel()
	if err := p.h.reportPresence(writeCtx, p.docID, state, p.actor); err != nil {
		slog.DebugContext(writeCtx, "agent presence update skipped",
			slog.String("document_id", p.docID),
			slog.Any("error", err))
	}
}

func (p *agentPresence) SetStatus(ctx context.Context, status, threadID string) {
	p.mu.Lock()
	if p.left {
		p.mu.Unlock()
		return
	}
	p.status = status
	if status == agentStatusWorking {
		p.thread = threadID
		p.workingSince = time.Now()
	} else {
		p.thread = ""
		p.workingSince = time.Time{}
	}
	p.mu.Unlock()
	p.Report(ctx)
}

// RefreshOnHeartbeat refreshes presence TTL while keeping "working" visible
// for at least minWorkingDwell after an event was dispatched so a heartbeat
// firing 100ms after event delivery does not prematurely wipe the indicator.
func (p *agentPresence) RefreshOnHeartbeat(ctx context.Context, minWorkingDwell time.Duration) {
	p.mu.Lock()
	if p.left {
		p.mu.Unlock()
		return
	}
	if p.status == agentStatusWorking && !p.workingSince.IsZero() && time.Since(p.workingSince) >= minWorkingDwell {
		p.status = agentStatusWatching
		p.thread = ""
		p.workingSince = time.Time{}
		p.lastHeartbeatEchoAt = time.Time{}
		p.lastHeartbeatThread = ""
	} else if p.status == agentStatusWorking {
		// Mark this self-emitted heartbeat so SyncFromEvent ignores our own
		// echo and never resets workingSince in an infinite loop.
		p.lastHeartbeatEchoAt = time.Now()
		p.lastHeartbeatThread = p.thread
	}
	p.mu.Unlock()
	p.Report(ctx)
}

// SyncFromEvent reconciles local presence state with out-of-band
// set_agent_status updates broadcast on the document live stream so periodic
// heartbeats never clobber an explicit "working" or "idle" transition.
func (p *agentPresence) SyncFromEvent(data json.RawMessage) {
	if len(data) == 0 {
		return
	}
	var st presence
	if json.Unmarshal(data, &st) != nil || st.Session != p.session {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if st.Left {
		p.left = true
		p.lastHeartbeatEchoAt = time.Time{}
		p.lastHeartbeatThread = ""
		return
	}
	p.left = false
	if st.AgentStatus != "" {
		if st.AgentStatus == agentStatusWorking {
			// Ignore our own heartbeat echo (and immediate SetStatus echo) so
			// workingSince decays cleanly after one dwell interval.
			if p.status == agentStatusWorking && p.thread == st.ThreadID {
				if !p.lastHeartbeatEchoAt.IsZero() && p.lastHeartbeatThread == st.ThreadID && time.Since(p.lastHeartbeatEchoAt) < 5*time.Second {
					p.lastHeartbeatEchoAt = time.Time{}
					p.lastHeartbeatThread = ""
					return
				}
				if !p.workingSince.IsZero() && time.Since(p.workingSince) < 5*time.Second {
					return
				}
			}
			p.status = st.AgentStatus
			p.thread = st.ThreadID
			p.workingSince = time.Now()
		} else {
			p.status = st.AgentStatus
			p.thread = ""
			p.workingSince = time.Time{}
			p.lastHeartbeatEchoAt = time.Time{}
			p.lastHeartbeatThread = ""
		}
	}
}

func (p *agentPresence) Leave(ctx context.Context) {
	p.mu.Lock()
	if p.left {
		p.mu.Unlock()
		return
	}
	p.left = true
	p.mu.Unlock()

	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), liveEventWriteTimeout)
	defer cancel()
	_ = p.h.appendPresence(writeCtx, p.docID, presence{Session: p.session, Left: true}, p.actor)
}

// agentCommentPayload is the structured callback payload delivered to an agent
// when a human comments, replies, edits, or reopens a comment on a document.
type agentCommentPayload struct {
	DocumentID       string             `json:"document_id"`
	DocumentTitle    string             `json:"document_title,omitempty"`
	CurrentVersionID string             `json:"current_version_id,omitempty"`
	Seq              int64              `json:"seq,omitempty"`
	Revision         int64              `json:"revision"`
	Action           string             `json:"action"`
	ThreadID         string             `json:"thread_id"`
	CommentID        string             `json:"comment_id"`
	ParentCommentID  string             `json:"parent_comment_id,omitempty"`
	Author           principalResponse  `json:"author"`
	TriggeredBy      *principalResponse `json:"triggered_by,omitempty"`
	AuthorIsSelfUser bool               `json:"author_is_self_user"`
	AuthorIsOwner    bool               `json:"author_is_owner"`
	Body             string             `json:"body"`
	Quote            string             `json:"quote,omitempty"`
	Anchor           *repo.Anchor       `json:"anchor,omitempty"`
	Thread           *commentResponse   `json:"thread,omitempty"`
	DocumentURL      string             `json:"document_url,omitempty"`
	CommentURL       string             `json:"comment_url,omitempty"`
}

// agentDocumentPayload is emitted for document.updated events when a human
// modifies a document's content.
type agentDocumentPayload struct {
	DocumentID       string             `json:"document_id"`
	DocumentTitle    string             `json:"document_title,omitempty"`
	CurrentVersionID string             `json:"current_version_id,omitempty"`
	Seq              int64              `json:"seq,omitempty"`
	Revision         int64              `json:"revision"`
	UpdatedBy        *principalResponse `json:"updated_by,omitempty"`
	DocumentURL      string             `json:"document_url,omitempty"`
}

// agentFeedbackPayload wraps either a human comment or an approval decision for
// the unified document.feedback event stream.
type agentFeedbackPayload struct {
	Kind          string               `json:"kind"` // "comment" or "approval"
	Action        string               `json:"action,omitempty"`
	Comment       *agentCommentPayload `json:"comment,omitempty"`
	ApprovalEvent *approvalStreamEvent `json:"approval_event,omitempty"`
	Document      string               `json:"document_id"`
	Revision      int64                `json:"revision"`
	Decisions     []approvalListItem   `json:"decisions,omitempty"`
}

func formatEventCursor(revision int64) string {
	return mcpEventsCursorPrefix + strconv.FormatInt(revision, 10)
}

func parseEventCursor(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	trimmed := strings.TrimPrefix(raw, mcpEventsCursorPrefix)
	rev, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || rev < 0 {
		return 0, fmt.Errorf("invalid cursor %q", raw)
	}
	return rev, nil
}

func normalizeAuthorFilter(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", authorFilterAny:
		return authorFilterAny, nil
	case authorFilterSelf:
		return authorFilterSelf, nil
	case authorFilterOwner:
		return authorFilterOwner, nil
	default:
		return "", fmt.Errorf("invalid author_filter %q: must be any, self, or owner", raw)
	}
}

func matchesAuthorFilter(filter string, author principalResponse, caller auth.Principal, doc repo.Document) bool {
	switch filter {
	case authorFilterSelf:
		return author.Type == caller.Type && author.ID == caller.ID
	case authorFilterOwner:
		return author.Type == doc.Owner.Type && author.ID == doc.Owner.ID
	default:
		return true
	}
}

// isActionableCommentAction reports whether a comment event action represents
// feedback that an agent should consider addressing (rather than a reaction,
// resolution, deletion, or anchor drift).
func isActionableCommentAction(action string) bool {
	switch action {
	case "", "created", "replied", "updated", "reopened":
		return true
	default:
		return false
	}
}

// parseApprovalStreamEvent extracts structured approval event metadata and
// reports whether the event represents a real approval decision or revocation
// (rather than assigning or removing a pending approver).
func parseApprovalStreamEvent(ev repo.DocumentKVEvent) (approvalStreamEvent, bool) {
	if len(ev.Data) == 0 {
		return approvalStreamEvent{Action: "decided"}, true
	}
	var ae approvalStreamEvent
	if json.Unmarshal(ev.Data, &ae) != nil {
		return approvalStreamEvent{Action: "decided"}, true
	}
	switch ae.Action {
	case "", repo.DecisionApproved, repo.DecisionRejected, "revoked":
		if ae.Action == "" {
			ae.Action = "decided"
		}
		if ae.Approver == nil && ev.UpdatedBy != nil && ev.UpdatedBy.ID != "" {
			p := principalJSON(*ev.UpdatedBy)
			ae.Approver = &p
		}
		return ae, true
	default:
		return approvalStreamEvent{}, false
	}
}

// findChangedMessage locates the specific comment or reply named by commentID
// inside thread, falling back to the newest message in the thread.
func findChangedMessage(thread *commentResponse, commentID string) *commentResponse {
	if thread == nil {
		return nil
	}
	if commentID != "" {
		if thread.ID == commentID {
			return thread
		}
		if thread.Replies != nil {
			for i := range *thread.Replies {
				if (*thread.Replies)[i].ID == commentID {
					return &(*thread.Replies)[i]
				}
			}
		}
	}
	if thread.Replies != nil && len(*thread.Replies) > 0 {
		return &(*thread.Replies)[len(*thread.Replies)-1]
	}
	return thread
}

func (h handlers) documentURLs(docID, commentID string) (docURL, commentURL string) {
	if origin := strings.TrimRight(h.deps.appOrigin, "/"); origin != "" {
		docURL = origin + "/app/d/" + url.PathEscape(docID)
		if commentID != "" {
			commentURL = docURL + "?comment=" + url.QueryEscape(commentID)
		}
	}
	return docURL, commentURL
}

// buildCommentEventPayload converts a persisted document live event into an
// actionable agentCommentPayload, returning (nil, false) when the event is not
// an actionable comment change or was authored by an agent (unless
// includeAgent is true). Uses ev.UpdatedBy for actor-loop filtering so a human
// reopening or editing an agent-authored thread still fires a callback.
func isAgentCommentEvent(ev repo.DocumentKVEvent, msg *commentResponse) bool {
	if ev.UpdatedBy != nil && ev.UpdatedBy.ID != "" {
		return ev.UpdatedBy.IsAgent()
	}
	return msg != nil && (msg.Author.Agent || msg.Author.Type == auth.PrincipalServiceAccount)
}

func decodeActionableCommentEvent(ev repo.DocumentKVEvent, includeAgent bool) (commentEvent, *commentResponse, bool) {
	if ev.Kind != repo.DocumentEventComments {
		return commentEvent{}, nil, false
	}
	if !includeAgent && ev.UpdatedBy != nil && ev.UpdatedBy.ID != "" && ev.UpdatedBy.IsAgent() {
		return commentEvent{}, nil, false
	}
	var ce commentEvent
	if len(ev.Data) == 0 || json.Unmarshal(ev.Data, &ce) != nil || ce.Thread == nil {
		return commentEvent{}, nil, false
	}
	if !isActionableCommentAction(ce.Action) || ce.Thread.Status == commentStatusResolved {
		return commentEvent{}, nil, false
	}
	msg := findChangedMessage(ce.Thread, ce.CommentID)
	if msg == nil {
		return commentEvent{}, nil, false
	}
	if !includeAgent && isAgentCommentEvent(ev, msg) {
		return commentEvent{}, nil, false
	}
	return ce, msg, true
}

func resolveCommentAction(action string, msg *commentResponse) string {
	if action != "" {
		return action
	}
	if msg.ParentCommentID != "" {
		return "replied"
	}
	return "created"
}

func (h handlers) buildCommentEventPayload(
	doc repo.Document,
	caller auth.Principal,
	ev repo.DocumentKVEvent,
	includeAgent bool,
	authorFilter string,
) (*agentCommentPayload, bool) {
	ce, msg, ok := decodeActionableCommentEvent(ev, includeAgent)
	if !ok {
		return nil, false
	}
	triggerActor := msg.Author
	var triggeredBy *principalResponse
	if ev.UpdatedBy != nil && ev.UpdatedBy.ID != "" {
		tb := principalJSON(*ev.UpdatedBy)
		triggerActor = tb
		triggeredBy = &tb
	}
	if !matchesAuthorFilter(authorFilter, triggerActor, caller, doc) {
		return nil, false
	}
	docURL, commentURL := h.documentURLs(doc.ID, msg.ID)
	return &agentCommentPayload{
		DocumentID:       doc.ID,
		DocumentTitle:    doc.Title,
		CurrentVersionID: doc.CurrentVersionID,
		Seq:              doc.Seq,
		Revision:         ev.Revision,
		Action:           resolveCommentAction(ce.Action, msg),
		ThreadID:         ce.Thread.ID,
		CommentID:        msg.ID,
		ParentCommentID:  msg.ParentCommentID,
		Author:           msg.Author,
		TriggeredBy:      triggeredBy,
		AuthorIsSelfUser: triggerActor.Type == caller.Type && triggerActor.ID == caller.ID && !triggerActor.Agent,
		AuthorIsOwner:    triggerActor.Type == doc.Owner.Type && triggerActor.ID == doc.Owner.ID && !triggerActor.Agent,
		Body:             msg.Body,
		Quote:            ce.Thread.SelectedText,
		Anchor:           ce.Thread.Anchor,
		Thread:           ce.Thread,
		DocumentURL:      docURL,
		CommentURL:       commentURL,
	}, true
}

func (h handlers) buildDocumentUpdatedPayload(doc repo.Document, caller auth.Principal, ev repo.DocumentKVEvent, includeAgent bool, authorFilter string) (*agentDocumentPayload, bool) {
	if ev.Kind != repo.DocumentEventDocument || ev.Revision == 0 {
		return nil, false
	}
	hasUpdatedBy := ev.UpdatedBy != nil && ev.UpdatedBy.ID != ""
	if !includeAgent && hasUpdatedBy && ev.UpdatedBy.IsAgent() {
		return nil, false
	}
	if authorFilter != authorFilterAny {
		if !hasUpdatedBy || !matchesAuthorFilter(authorFilter, principalJSON(*ev.UpdatedBy), caller, doc) {
			return nil, false
		}
	}
	var by *principalResponse
	if hasUpdatedBy {
		p := principalJSON(*ev.UpdatedBy)
		by = &p
	}
	docURL, _ := h.documentURLs(doc.ID, "")
	return &agentDocumentPayload{
		DocumentID:       doc.ID,
		DocumentTitle:    doc.Title,
		CurrentVersionID: doc.CurrentVersionID,
		Seq:              doc.Seq,
		Revision:         ev.Revision,
		UpdatedBy:        by,
		DocumentURL:      docURL,
	}, true
}

// latestDecisions returns the current decided approval items on doc's latest
// version so feedback events carry actionable approve/reject decisions directly.
func (h handlers) latestDecisions(ctx context.Context, docID string) []approvalListItem {
	doc, err := h.deps.repository.GetDocument(ctx, docID)
	if err != nil || doc.CurrentVersionID == "" {
		return nil
	}
	ver, err := h.deps.repository.GetVersion(ctx, doc.CurrentVersionID)
	if err != nil {
		return nil
	}
	approvals, err := h.deps.repository.ListApprovals(ctx, docID, ver.SHA256)
	if err != nil {
		return nil
	}
	out := make([]approvalListItem, 0, len(approvals))
	for _, a := range approvals {
		decision := a.Decision
		out = append(out, approvalListItem{
			ID:            a.ID,
			Approver:      principalJSON(a.Approver),
			Decision:      &decision,
			Note:          a.Note,
			DecidedAt:     a.DecidedAt,
			VersionID:     a.VersionID,
			VersionNumber: a.VersionNumber,
		})
	}
	return out
}

// pendingHumanThreads returns open comment threads on doc whose latest
// message was written by a human matching authorFilter (awaiting an agent
// response).
func (h handlers) pendingHumanThreads(
	ctx context.Context,
	doc repo.Document,
	viewer auth.Principal,
	includeAgent bool,
	authorFilter string,
) ([]commentResponse, error) {
	items, err := h.deps.repository.ListComments(ctx, doc.ID, commentStatusOpen, "")
	if err != nil {
		return nil, err
	}
	threads := commentsJSON(items, doc.CurrentVersionID, h.placementOf(ctx, doc.Format, doc.CurrentVersionID), viewer)
	out := make([]commentResponse, 0, len(threads))
	for _, t := range threads {
		latest := findChangedMessage(&t, "")
		if latest == nil {
			continue
		}
		if !includeAgent && (latest.Author.Agent || latest.Author.Type == auth.PrincipalServiceAccount) {
			continue
		}
		if !matchesAuthorFilter(authorFilter, latest.Author, viewer, doc) {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

// upsertThread replaces or appends thread in list by ID so a batch of edits
// to the same thread before settle produces one clean up-to-date thread entry.
func upsertThread(list []commentResponse, thread commentResponse) []commentResponse {
	idx := slices.IndexFunc(list, func(existing commentResponse) bool { return existing.ID == thread.ID })
	if idx >= 0 {
		list[idx] = thread
		return list
	}
	return append(list, thread)
}

func eventTimestampMillis(rfc3339 string) int64 {
	if t, err := time.Parse(time.RFC3339Nano, rfc3339); err == nil {
		return t.UnixMilli()
	}
	return time.Now().UnixMilli()
}
