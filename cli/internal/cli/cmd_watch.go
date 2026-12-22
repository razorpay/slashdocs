package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

type watchBatch struct {
	Event            string            `json:"event"`
	DocumentID       string            `json:"document_id"`
	DocumentURL      string            `json:"document_url"`
	Revision         int64             `json:"revision"`
	Threads          []json.RawMessage `json:"threads"`
	Decisions        []json.RawMessage `json:"decisions,omitempty"`
	triggerCommentID string
}

type trackedThread struct {
	raw       json.RawMessage
	threadID  string
	commentID string
	action    string
}

func watchCmd(g *globals, out io.Writer) *cobra.Command {
	var (
		execCmd      string
		settle       time.Duration
		timeout      time.Duration
		fromRevision int64
		once         bool
		failFast     bool
		includeAppr  bool
		includeAgent bool
		includePend  bool
	)
	cmd := &cobra.Command{
		Use:   "watch <doc_id>",
		Short: "Stream human comments in real time and invoke a callback (no polling)",
		Long: `Watch a document over a persistent live push connection (WebSocket with SSE
fallback — no polling) and emit or dispatch human comments and approval
decisions as they arrive.

While connected, slashdocs shows live agent presence on the document so readers
know an agent is watching and when it is addressing a comment.

Without --exec, watch writes one JSON batch per line (NDJSON) to stdout with keys:
  event ("comment" | "approval" | "feedback"), document_id, document_url,
  revision, threads, and optional decisions.

With --exec <command>, watch runs the command via sh -c for each settled batch,
passing the JSON payload on stdin, writing it to $SLASHDOCS_BATCH_FILE, and
exporting these environment variables:
  SLASHDOCS_EVENT, SLASHDOCS_DOC_ID, SLASHDOCS_DOC_URL, SLASHDOCS_REVISION,
  SLASHDOCS_THREAD_COUNT, SLASHDOCS_DECISION_COUNT, SLASHDOCS_BATCH_FILE,
  SLASHDOCS_THREAD_ID, SLASHDOCS_COMMENT_ID, SLASHDOCS_COMMENT_BODY,
  SLASHDOCS_QUOTE, SLASHDOCS_AUTHOR_NAME, SLASHDOCS_AUTHOR_EMAIL,
  SLASHDOCS_DECISION, SLASHDOCS_DECISION_NOTE, SLASHDOCS_APPROVER_NAME,
  SLASHDOCS_APPROVER_EMAIL.

While the command runs, presence switches to "working"; any comments that arrive
during execution coalesce into the next batch and run right after. In continuous
mode, non-zero callback exits are logged to stderr and watching continues unless
--fail-fast is set.`,
		Example: "  slashdocs docs watch doc_123\n" +
			"  slashdocs docs watch doc_123 --once --settle 5s\n" +
			"  slashdocs docs watch doc_123 --exec 'claude -p \"Address the slashdocs comments in $SLASHDOCS_BATCH_FILE\"'",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if settle < 0 {
				return usageError{errors.New("--settle must not be negative")}
			}
			if timeout < 0 {
				return usageError{errors.New("--timeout must not be negative")}
			}
			if fromRevision < 0 {
				return usageError{errors.New("--from-revision must not be negative")}
			}
			if g.local {
				return errors.New("slashdocs local does not support live event streams; use `slashdocs --local docs wait <doc_id>` or connect to a slashdocs server")
			}
			docID := args[0]
			cl, err := client(g)
			if err != nil {
				return err
			}
			ctx, stopSig := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stopSig()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			return runWatch(ctx, g, cl, out, watchOptions{
				docID:                docID,
				execCmd:              execCmd,
				settle:               settle,
				fromRevision:         fromRevision,
				fromRevisionExplicit: cmd.Flags().Changed("from-revision"),
				once:                 once,
				failFast:             failFast,
				includeApprovals:     includeAppr,
				includeAgentComments: includeAgent,
				includePending:       includePend,
			})
		},
	}
	cmd.Flags().StringVar(&execCmd, "exec", "", "shell command to invoke on each human comment batch (receives JSON on stdin, $SLASHDOCS_BATCH_FILE, and SLASHDOCS_* env vars)")
	cmd.Flags().DurationVar(&settle, "settle", 3*time.Second, "quiet window after a comment before dispatching the batch (0s for instant)")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "stop watching after this duration (0 = watch until interrupted)")
	cmd.Flags().Int64Var(&fromRevision, "from-revision", 0, "start streaming after this document event revision")
	cmd.Flags().BoolVar(&once, "once", false, "exit after handling the first batch")
	cmd.Flags().BoolVar(&failFast, "fail-fast", false, "exit immediately if --exec returns a non-zero exit code (default: log and continue watching)")
	cmd.Flags().BoolVar(&includeAppr, "include-approvals", true, "dispatch immediately when an approver approves, rejects, or revokes")
	cmd.Flags().BoolVar(&includeAgent, "include-agent-comments", false, "also dispatch comments authored by agents")
	cmd.Flags().BoolVar(&includePend, "include-pending", true, "dispatch already-open human threads awaiting a reply on first startup")
	return cmd
}

type watchOptions struct {
	docID                string
	execCmd              string
	settle               time.Duration
	fromRevision         int64
	fromRevisionExplicit bool
	once                 bool
	failFast             bool
	includeApprovals     bool
	includeAgentComments bool
	includePending       bool
}

// presenceController coordinates live agent status across stream reconnects
// and the async batch dispatcher without use-after-close or out-of-order races.
type presenceController struct {
	mu       sync.Mutex
	sendMu   sync.Mutex
	stream   documentStream
	status   string
	threadID string
}

func newPresenceController() *presenceController {
	return &presenceController{status: "watching"}
}

func (p *presenceController) currentState() (string, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status, p.threadID
}

func (p *presenceController) syncLatest(ctx context.Context, target documentStream) {
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	p.mu.Lock()
	s := p.stream
	status, threadID := p.status, p.threadID
	p.mu.Unlock()
	if s == nil || (target != nil && s != target) {
		return
	}
	s.SetStatus(ctx, status, threadID)
}

func (p *presenceController) attach(ctx context.Context, s documentStream, dialedStatus, dialedThreadID string) {
	p.mu.Lock()
	p.stream = s
	needSync := p.status != dialedStatus || p.threadID != dialedThreadID
	p.mu.Unlock()
	if needSync {
		p.syncLatest(ctx, s)
	}
}

func (p *presenceController) detach(s documentStream) {
	p.mu.Lock()
	if p.stream == s {
		p.stream = nil
	}
	p.mu.Unlock()
}

func (p *presenceController) setStatus(ctx context.Context, status, threadID string) {
	p.mu.Lock()
	p.status = status
	if status == "working" {
		p.threadID = threadID
	} else {
		p.threadID = ""
	}
	p.mu.Unlock()
	p.syncLatest(ctx, nil)
}

// coalescingBatchQueue holds settled batches waiting for the dispatcher. It
// never blocks the stream reader (even during a 5-minute --exec call) and
// merges newly arrived threads by ID into one fresh up-to-date batch.
type coalescingBatchQueue struct {
	mu        sync.Mutex
	pending   *watchBatch
	inFlight  int
	hadFailed bool
	closed    bool
	notify    chan struct{}
}

func newCoalescingBatchQueue() *coalescingBatchQueue {
	return &coalescingBatchQueue{notify: make(chan struct{}, 1)}
}

func (q *coalescingBatchQueue) push(b watchBatch) {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	if q.pending == nil {
		cp := b
		q.pending = &cp
	} else {
		for _, t := range b.Threads {
			q.pending.Threads = upsertRawThread(q.pending.Threads, t)
		}
		for _, d := range b.Decisions {
			q.pending.Decisions = upsertRawThread(q.pending.Decisions, d)
		}
		if b.Revision > q.pending.Revision {
			q.pending.Revision = b.Revision
		}
		if b.triggerCommentID != "" && len(b.Threads) > 0 && rawObjectID(b.Threads[0]) == firstThreadID(q.pending.Threads) {
			q.pending.triggerCommentID = b.triggerCommentID
		}
		switch {
		case len(q.pending.Threads) > 0 && len(q.pending.Decisions) > 0:
			q.pending.Event = "feedback"
		case len(q.pending.Decisions) > 0:
			q.pending.Event = "approval"
		default:
			q.pending.Event = "comment"
		}
	}
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *coalescingBatchQueue) take() (watchBatch, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending == nil {
		return watchBatch{}, false
	}
	b := *q.pending
	q.pending = nil
	q.inFlight++
	return b, true
}

func (q *coalescingBatchQueue) finish(succeeded bool) {
	q.mu.Lock()
	if q.inFlight > 0 {
		q.inFlight--
	}
	if !succeeded {
		q.hadFailed = true
	}
	q.mu.Unlock()
}

func (q *coalescingBatchQueue) allPersisted() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pending == nil && q.inFlight == 0 && !q.hadFailed
}

func (q *coalescingBatchQueue) close() {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.notify)
	}
	q.mu.Unlock()
}

func runWatch(ctx context.Context, g *globals, cl *Client, out io.Writer, opts watchOptions) error {
	r := &watchRunner{
		ctx:                   ctx,
		g:                     g,
		cl:                    cl,
		out:                   out,
		opts:                  opts,
		session:               randomAgentSession(),
		docURL:                browserURL(cl.baseURL(), "/app/d/%s", opts.docID),
		presCtrl:              newPresenceController(),
		queue:                 newCoalescingBatchQueue(),
		dispatchErrCh:         make(chan error, 1),
		dispatchedMsgByThread: map[string]string{},
		seenDecisions:         map[string]bool{},
		backoff:               time.Second,
	}
	return r.run()
}

type watchRunner struct {
	ctx  context.Context
	g    *globals
	cl   *Client
	out  io.Writer
	opts watchOptions

	currentVersionID string
	afterRev         int64
	session          string
	docURL           string
	presCtrl         *presenceController
	queue            *coalescingBatchQueue

	dispatchCtx    context.Context
	cancelDispatch context.CancelFunc
	dispatchErrCh  chan error
	wroteStdout    bool
	stdoutMu       sync.Mutex

	pendingChecked        bool
	onceDispatched        bool
	dispatchedMsgByThread map[string]string
	seenDecisions         map[string]bool
	decisionsSeeded       bool

	// Keep unsettled state outside the reconnect loop so transient drops
	// preserve the settle window and never flush half-finished batches.
	pendingThreads   []trackedThread
	pendingDecisions []json.RawMessage
	settleTimer      *time.Timer
	settleCh         <-chan time.Time
	backoff          time.Duration
}

func (r *watchRunner) run() error {
	if err := r.loadDocumentVersion(); err != nil {
		return err
	}
	r.initCursorAndFlags()
	r.dispatchCtx, r.cancelDispatch = context.WithCancel(r.ctx)
	defer r.cancelDispatch()
	defer r.stopSettle()

	go r.runDispatcher()

	if err := r.watchLoop(); err != nil {
		return err
	}
	r.queue.close()
	if err := <-r.dispatchErrCh; err != nil {
		return err
	}
	r.persistIdleRevision()
	return nil
}

func (r *watchRunner) loadDocumentVersion() error {
	var docMeta struct {
		CurrentVersionID string `json:"current_version_id"`
	}
	b, err := r.cl.doContext(r.ctx, "GET", apiPath("/v1/documents/%s", r.opts.docID), nil, "")
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.Status == 401 || apiErr.Status == 403 || apiErr.Status == 404) {
			return err
		}
		return nil
	}
	_ = json.Unmarshal(b, &docMeta)
	r.currentVersionID = docMeta.CurrentVersionID
	return nil
}

func (r *watchRunner) initCursorAndFlags() {
	_, cx, _ := currentContext(r.g)
	// -1 is the live-edge sentinel (omit after_revision query param); >= 0
	// explicitly replays persisted events after that revision (including 0).
	r.afterRev = -1
	if r.opts.fromRevisionExplicit {
		r.afterRev = r.opts.fromRevision
	} else if cx != nil && cx.Reviews[r.opts.docID] != nil && cx.Reviews[r.opts.docID].LastRevision > 0 {
		r.afterRev = cx.Reviews[r.opts.docID].LastRevision
	}
	// Skip startup pending scan when resuming from a known LastRevision or
	// explicit --from-revision: the stream replay delivers offline events
	// exactly once without double-dispatching.
	r.pendingChecked = !r.opts.includePending || r.opts.fromRevisionExplicit || r.afterRev >= 0
	r.decisionsSeeded = !r.opts.includeApprovals || r.opts.fromRevisionExplicit || r.afterRev >= 0
}

func (r *watchRunner) markStdout() {
	r.stdoutMu.Lock()
	r.wroteStdout = true
	r.stdoutMu.Unlock()
}

func (r *watchRunner) wrapIfReported(err error) error {
	r.stdoutMu.Lock()
	alreadyWrote := r.wroteStdout
	r.stdoutMu.Unlock()
	if alreadyWrote && r.g.json {
		return reportedError{err}
	}
	return err
}

func (r *watchRunner) runDispatcher() {
	defer close(r.dispatchErrCh)
	for {
		select {
		case <-r.dispatchCtx.Done():
			return
		case _, ok := <-r.queue.notify:
			if r.drainQueue(ok) {
				return
			}
		}
	}
}

func (r *watchRunner) drainQueue(channelOpen bool) bool {
	for {
		if r.dispatchCtx.Err() != nil {
			return true
		}
		batch, has := r.queue.take()
		if !has {
			return !channelOpen
		}
		if r.processDispatchedBatch(batch) {
			return true
		}
	}
}

func (r *watchRunner) processDispatchedBatch(batch watchBatch) bool {
	threadID := firstThreadID(batch.Threads)
	if r.g.verbose {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs watch: dispatching %s batch (threads=%d decisions=%d rev=%d)\n", batch.Event, len(batch.Threads), len(batch.Decisions), batch.Revision)
	}
	r.presCtrl.setStatus(r.dispatchCtx, "working", threadID)
	err := dispatchWatchBatch(r.dispatchCtx, r.g, r.out, r.opts, batch, r.markStdout)
	if !r.opts.once && r.dispatchCtx.Err() == nil {
		r.presCtrl.setStatus(r.dispatchCtx, "watching", "")
	}
	if err != nil {
		return r.handleDispatchError(err)
	}
	_ = updateReview(r.g, r.opts.docID, func(rev *Review) {
		if batch.Revision > rev.LastRevision {
			rev.LastRevision = batch.Revision
		}
		rev.Since = time.Now()
	})
	r.queue.finish(true)
	if r.opts.once {
		r.cancelDispatch()
		return true
	}
	return false
}

func (r *watchRunner) handleDispatchError(err error) bool {
	r.queue.finish(false)
	if r.opts.once || r.opts.failFast || r.opts.execCmd == "" {
		r.dispatchErrCh <- r.wrapIfReported(err)
		r.cancelDispatch()
		return true
	}
	if r.dispatchCtx.Err() == nil {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs watch: callback failed (continuing): %v\n", err)
	}
	return false
}

func (r *watchRunner) stopSettle() {
	if r.settleTimer != nil {
		r.settleTimer.Stop()
		r.settleCh = nil
	}
}

func (r *watchRunner) flushBatch() {
	if len(r.pendingThreads) == 0 && len(r.pendingDecisions) == 0 {
		return
	}
	kind := watchBatchEventKind(len(r.pendingThreads), len(r.pendingDecisions))
	rawThreads := make([]json.RawMessage, 0, len(r.pendingThreads))
	triggerID := ""
	for i, tt := range r.pendingThreads {
		rawThreads = append(rawThreads, tt.raw)
		if i == 0 {
			triggerID = tt.commentID
		}
	}
	batch := watchBatch{
		Event:            kind,
		DocumentID:       r.opts.docID,
		DocumentURL:      r.docURL,
		Revision:         max(r.afterRev, 0),
		Threads:          rawThreads,
		Decisions:        r.pendingDecisions,
		triggerCommentID: triggerID,
	}
	r.pendingThreads = nil
	r.pendingDecisions = nil
	r.stopSettle()
	if r.opts.once {
		r.onceDispatched = true
	}
	r.queue.push(batch)
}

func watchBatchEventKind(threadCount, decisionCount int) string {
	switch {
	case decisionCount > 0 && threadCount > 0:
		return "feedback"
	case decisionCount > 0:
		return "approval"
	default:
		return "comment"
	}
}

func (r *watchRunner) resetSettle() {
	if r.opts.settle <= 0 {
		r.flushBatch()
		return
	}
	if r.settleTimer == nil {
		r.settleTimer = time.NewTimer(r.opts.settle)
	} else {
		if !r.settleTimer.Stop() {
			select {
			case <-r.settleTimer.C:
			default:
			}
		}
		r.settleTimer.Reset(r.opts.settle)
	}
	r.settleCh = r.settleTimer.C
}

func (r *watchRunner) abortFatal(err error) error {
	r.queue.close()
	<-r.dispatchErrCh
	return r.wrapIfReported(err)
}

func (r *watchRunner) waitBackoff() bool {
	reconnectTimer := time.NewTimer(r.backoff)
	select {
	case <-r.dispatchCtx.Done():
		reconnectTimer.Stop()
		return false
	case <-r.settleCh:
		reconnectTimer.Stop()
		r.settleCh = nil
		if !r.onceDispatched {
			r.flushBatch()
		}
		return true
	case <-reconnectTimer.C:
		r.backoff = min(r.backoff*2, 30*time.Second)
		return true
	}
}

func (r *watchRunner) watchLoop() error {
	const healthyStreamWindow = 10 * time.Second
	for r.dispatchCtx.Err() == nil {
		status, threadID := r.presCtrl.currentState()
		stream, err := openDocumentStream(r.dispatchCtx, r.cl, r.opts.docID, r.currentVersionID, r.session, r.afterRev, status, threadID)
		if err != nil {
			if errors.Is(err, errStreamRefused) || errors.Is(err, errStreamUnsupported) {
				return r.abortFatal(err)
			}
			if r.dispatchCtx.Err() != nil {
				return nil
			}
			if r.g.verbose {
				_, _ = fmt.Fprintf(os.Stderr, "slashdocs watch: stream connect failed (%v); retrying in %s\n", err, r.backoff)
			}
			if !r.waitBackoff() {
				return nil
			}
			continue
		}
		if stream == nil {
			continue
		}
		if err := r.runConnectedStream(stream, status, threadID, healthyStreamWindow); err != nil {
			return err
		}
	}
	return nil
}

func (r *watchRunner) runConnectedStream(stream documentStream, status, threadID string, healthyWindow time.Duration) error {
	connectedAt := time.Now()
	if r.g.verbose {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs watch: connected via %s (doc=%s after_rev=%d)\n", stream.Transport(), r.opts.docID, r.afterRev)
	}
	r.presCtrl.attach(r.dispatchCtx, stream, status, threadID)
	r.seedInitialState()
	r.readStreamEvents(stream)

	streamErr := stream.Err()
	r.presCtrl.detach(stream)
	stream.Close()
	if errors.Is(streamErr, errStreamRefused) {
		return r.abortFatal(streamErr)
	}
	if r.dispatchCtx.Err() != nil {
		return nil
	}
	if time.Since(connectedAt) >= healthyWindow {
		r.backoff = time.Second
	}
	if r.g.verbose {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs watch: stream disconnected (%v); reconnecting in %s\n", streamErr, r.backoff)
	}
	r.waitBackoff()
	return nil
}

func (r *watchRunner) seedInitialState() {
	if !r.decisionsSeeded {
		r.decisionsSeeded = true
		if existing, err := fetchCurrentDecisions(r.dispatchCtx, r.cl, r.opts.docID, r.opts.includeAgentComments); err == nil {
			_ = filterNewDecisions(existing, r.seenDecisions)
		}
	}
	if r.pendingChecked {
		return
	}
	r.pendingChecked = true
	pending, err := fetchPendingHumanThreads(r.dispatchCtx, r.cl, r.opts.docID, r.opts.includeAgentComments)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs watch: could not load pending comments: %v\n", err)
		return
	}
	if len(pending) == 0 {
		return
	}
	rawThreads := make([]json.RawMessage, 0, len(pending))
	for _, pt := range pending {
		rawThreads = append(rawThreads, pt.raw)
		if pt.threadID != "" && pt.commentID != "" {
			r.dispatchedMsgByThread[pt.threadID] = pt.commentID
		}
	}
	if r.opts.once {
		r.onceDispatched = true
	}
	r.queue.push(watchBatch{
		Event:            "comment",
		DocumentID:       r.opts.docID,
		DocumentURL:      r.docURL,
		Revision:         max(r.afterRev, 0),
		Threads:          rawThreads,
		triggerCommentID: pending[0].commentID,
	})
}

func (r *watchRunner) readStreamEvents(stream documentStream) {
	for {
		select {
		case <-r.dispatchCtx.Done():
			return
		case <-r.settleCh:
			r.settleCh = nil
			if !r.onceDispatched {
				r.flushBatch()
			}
		case ev, ok := <-stream.Events():
			if !ok {
				return
			}
			r.handleStreamEvent(ev)
		}
	}
}

func (r *watchRunner) handleStreamEvent(ev streamEvent) {
	if r.onceDispatched {
		// Drain without advancing afterRev so events arriving while
		// --once is finishing its callback are never silently skipped
		// on the next run.
		return
	}
	if ev.Revision > 0 && ev.Revision > r.afterRev {
		r.afterRev = ev.Revision
	}
	switch ev.Kind {
	case "comments":
		r.handleCommentEvent(ev)
	case "approvals":
		r.handleApprovalEvent(ev)
	}
}

func (r *watchRunner) prunePendingThread(id string) {
	r.pendingThreads = removeTrackedThread(r.pendingThreads, id)
	if len(r.pendingThreads) == 0 && len(r.pendingDecisions) == 0 {
		r.stopSettle()
	}
}

func (r *watchRunner) handleNonActionableComment(ev streamEvent) bool {
	// Prune threads resolved, root-deleted, or answered by an agent
	// before the settle window expires so we never dispatch ghosts.
	// If only a reply was deleted on a surviving human thread, refresh
	// the tracked thread instead of dropping it.
	var ce streamCommentEvent
	if len(ev.Data) == 0 || json.Unmarshal(ev.Data, &ce) != nil || ce.ID == "" {
		return false
	}
	if ce.Action == "deleted" {
		prune, surviving, hasSurviving := inspectDeletedCommentEvent(ce, r.opts.includeAgentComments)
		if prune {
			r.prunePendingThread(ce.ID)
		} else if hasSurviving && hasTrackedThread(r.pendingThreads, ce.ID) {
			r.pendingThreads = upsertTrackedThread(r.pendingThreads, surviving)
		}
		return true
	}
	if ce.Action == "resolved" || (!r.opts.includeAgentComments && ev.UpdatedBy != nil && ev.UpdatedBy.isAgent() && ce.Action == "replied") {
		r.prunePendingThread(ce.ID)
		return true
	}
	return false
}

func (r *watchRunner) handleCommentEvent(ev streamEvent) {
	if r.handleNonActionableComment(ev) {
		return
	}
	tt, ok := actionableThreadFromStreamEvent(ev, r.opts.includeAgentComments)
	if !ok {
		return
	}
	// Deduplicate repeated startup/replay deliveries of the same
	// created/replied message, but NEVER suppress edits or reopens
	// which carry the same comment_id with new state.
	dedupAction := tt.action == "" || tt.action == "created" || tt.action == "replied"
	if dedupAction && tt.commentID != "" && r.dispatchedMsgByThread[tt.threadID] == tt.commentID {
		return
	}
	if tt.threadID != "" && tt.commentID != "" {
		r.dispatchedMsgByThread[tt.threadID] = tt.commentID
	}
	r.pendingThreads = upsertTrackedThread(r.pendingThreads, tt)
	r.resetSettle()
}

func (r *watchRunner) handleApprovalEvent(ev streamEvent) {
	if !r.opts.includeApprovals {
		return
	}
	if !r.opts.includeAgentComments && ev.UpdatedBy != nil && ev.UpdatedBy.isAgent() {
		return
	}
	ae, actionable := parseStreamApprovalEvent(ev)
	if !actionable {
		return
	}
	if ae.Action == "revoked" {
		forgetSeenDecision(r.seenDecisions, ae.ApprovalID)
		r.enqueueApprovalEventFallback(ae, ev.UpdatedBy)
		return
	}
	decisions, err := fetchCurrentDecisions(r.dispatchCtx, r.cl, r.opts.docID, r.opts.includeAgentComments)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs watch: could not load approvals: %v\n", err)
		if ae.ApprovalID != "" {
			r.enqueueApprovalEventFallback(ae, ev.UpdatedBy)
		}
		return
	}
	fresh := r.selectFreshDecisions(decisions, ae, ev.UpdatedBy)
	if len(fresh) == 0 {
		return
	}
	for _, d := range fresh {
		r.pendingDecisions = upsertRawThread(r.pendingDecisions, d)
	}
	r.flushBatch()
}

func (r *watchRunner) enqueueApprovalEventFallback(ae streamApprovalEvent, actor *streamPrincipal) {
	if rawEv := marshalApprovalEventDecision(ae, actor); len(rawEv) > 0 {
		r.pendingDecisions = upsertRawThread(r.pendingDecisions, rawEv)
		r.flushBatch()
	}
}

func (r *watchRunner) selectFreshDecisions(decisions []json.RawMessage, ae streamApprovalEvent, actor *streamPrincipal) []json.RawMessage {
	if ae.ApprovalID == "" {
		return filterNewDecisions(decisions, r.seenDecisions)
	}
	// Match ONLY the specific decision that triggered this event so
	// pre-existing approvals never overwrite SLASHDOCS_DECISION.
	matched := filterDecisionByID(decisions, ae.ApprovalID)
	fresh := filterNewDecisions(matched, r.seenDecisions)
	if len(fresh) == 0 && len(matched) == 0 {
		if rawEv := marshalApprovalEventDecision(ae, actor); len(rawEv) > 0 {
			return []json.RawMessage{rawEv}
		}
	}
	return fresh
}

func (r *watchRunner) persistIdleRevision() {
	// Only persist afterRev on clean idle exit when nothing is pending,
	// queued, in-flight, or failed; dispatched batches already persisted
	// batch.Revision inside the dispatcher upon success.
	if !r.onceDispatched && len(r.pendingThreads) == 0 && len(r.pendingDecisions) == 0 && r.queue.allPersisted() && r.afterRev > 0 {
		_ = updateReview(r.g, r.opts.docID, func(rev *Review) {
			if r.afterRev > rev.LastRevision {
				rev.LastRevision = r.afterRev
			}
		})
	}
}

func dispatchWatchBatch(ctx context.Context, g *globals, out io.Writer, opts watchOptions, batch watchBatch, markStdout func()) error {
	payload, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	if opts.execCmd == "" {
		if g.quiet {
			return nil
		}
		markStdout()
		_, err := fmt.Fprintf(out, "%s\n", payload)
		return err
	}
	// Write the JSON batch to a private temp file so CLIs that don't read stdin
	// cleanly can reference $SLASHDOCS_BATCH_FILE.
	tmpFile, err := os.CreateTemp("", "slashdocs-batch-*.json")
	if err != nil {
		return err
	}
	batchPath := tmpFile.Name()
	_ = tmpFile.Chmod(0600)
	_, writeErr := tmpFile.Write(append(payload, '\n'))
	closeErr := tmpFile.Close()
	defer func() { _ = os.Remove(batchPath) }()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}

	// Run callback command via sh -c with the event JSON on stdin, a temp file
	// at $SLASHDOCS_BATCH_FILE, and clean SLASHDOCS_* environment variables.
	//nolint:gosec // --exec is an explicit user-supplied callback command.
	c := exec.CommandContext(ctx, "sh", "-c", opts.execCmd)
	configureExecProcessGroup(c)
	c.Stdin = bytes.NewReader(append(payload, '\n'))
	c.Stdout = &trackingWriter{w: out, onWrite: markStdout}
	c.Stderr = os.Stderr
	c.Env = append(os.Environ(), watchEnvVars(batch, batchPath)...)
	return c.Run()
}

type trackingWriter struct {
	w       io.Writer
	onWrite func()
}

func (tw *trackingWriter) Write(p []byte) (int, error) {
	n, err := tw.w.Write(p)
	if n > 0 && tw.onWrite != nil {
		tw.onWrite()
	}
	return n, err
}

func watchEnvVars(batch watchBatch, batchFile string) []string {
	vars := []string{
		"SLASHDOCS_EVENT=" + batch.Event,
		"SLASHDOCS_DOC_ID=" + batch.DocumentID,
		"SLASHDOCS_DOC_URL=" + batch.DocumentURL,
		"SLASHDOCS_REVISION=" + strconv.FormatInt(batch.Revision, 10),
		"SLASHDOCS_THREAD_COUNT=" + strconv.Itoa(len(batch.Threads)),
		"SLASHDOCS_DECISION_COUNT=" + strconv.Itoa(len(batch.Decisions)),
	}
	if batchFile != "" {
		vars = append(vars, "SLASHDOCS_BATCH_FILE="+batchFile)
	}
	if len(batch.Threads) > 0 {
		var root struct {
			ID           string          `json:"id"`
			Body         string          `json:"body"`
			SelectedText string          `json:"selected_text"`
			Author       streamPrincipal `json:"author"`
			Replies      []struct {
				ID     string          `json:"id"`
				Body   string          `json:"body"`
				Author streamPrincipal `json:"author"`
			} `json:"replies"`
		}
		if json.Unmarshal(batch.Threads[0], &root) == nil {
			commentID := root.ID
			body := root.Body
			author := root.Author
			matchedTrigger := false
			if batch.triggerCommentID != "" {
				if batch.triggerCommentID == root.ID {
					matchedTrigger = true
				} else {
					for _, r := range root.Replies {
						if r.ID == batch.triggerCommentID {
							commentID = r.ID
							body = r.Body
							author = r.Author
							matchedTrigger = true
							break
						}
					}
				}
			}
			if !matchedTrigger && len(root.Replies) > 0 {
				last := root.Replies[len(root.Replies)-1]
				commentID = last.ID
				body = last.Body
				author = last.Author
			}
			vars = append(vars,
				"SLASHDOCS_THREAD_ID="+root.ID,
				"SLASHDOCS_COMMENT_ID="+commentID,
				"SLASHDOCS_COMMENT_BODY="+body,
				"SLASHDOCS_QUOTE="+root.SelectedText,
				"SLASHDOCS_AUTHOR_NAME="+author.Name,
				"SLASHDOCS_AUTHOR_EMAIL="+author.Email,
			)
		}
	}
	if len(batch.Decisions) > 0 {
		var dec struct {
			Decision *string         `json:"decision"`
			Note     string          `json:"note"`
			Approver streamPrincipal `json:"approver"`
		}
		if json.Unmarshal(batch.Decisions[0], &dec) == nil {
			if dec.Decision != nil {
				vars = append(vars, "SLASHDOCS_DECISION="+*dec.Decision)
			}
			vars = append(vars,
				"SLASHDOCS_DECISION_NOTE="+dec.Note,
				"SLASHDOCS_APPROVER_NAME="+dec.Approver.Name,
				"SLASHDOCS_APPROVER_EMAIL="+dec.Approver.Email,
			)
		}
	}
	return vars
}

func isActionableStreamApproval(ev streamEvent) bool {
	_, ok := parseStreamApprovalEvent(ev)
	return ok
}

func parseStreamApprovalEvent(ev streamEvent) (streamApprovalEvent, bool) {
	if len(ev.Data) == 0 {
		return streamApprovalEvent{}, true
	}
	var ae streamApprovalEvent
	if json.Unmarshal(ev.Data, &ae) != nil {
		return streamApprovalEvent{}, true
	}
	switch ae.Action {
	case "", "approved", "rejected", "revoked":
		return ae, true
	default:
		return ae, false
	}
}

func forgetSeenDecision(seen map[string]bool, approvalID string) {
	if approvalID == "" {
		return
	}
	prefix := approvalID + "|"
	for k := range seen {
		if strings.HasPrefix(k, prefix) {
			delete(seen, k)
		}
	}
}

func marshalApprovalEventDecision(ae streamApprovalEvent, fallbackActor *streamPrincipal) json.RawMessage {
	approver := ae.Approver
	if approver == nil {
		approver = fallbackActor
	}
	decision := ae.Decision
	if decision == "" {
		decision = ae.Action
	}
	if decision == "" {
		return nil
	}
	payload := struct {
		ID       string           `json:"id,omitempty"`
		Action   string           `json:"action,omitempty"`
		Decision *string          `json:"decision"`
		Note     string           `json:"note,omitempty"`
		Approver *streamPrincipal `json:"approver,omitempty"`
	}{
		ID:       ae.ApprovalID,
		Action:   ae.Action,
		Decision: &decision,
		Note:     ae.Note,
		Approver: approver,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return b
}

func filterDecisionByID(decisions []json.RawMessage, approvalID string) []json.RawMessage {
	var out []json.RawMessage
	for _, raw := range decisions {
		if rawObjectID(raw) == approvalID {
			out = append(out, raw)
		}
	}
	return out
}

func removeTrackedThread(list []trackedThread, threadID string) []trackedThread {
	if threadID == "" || len(list) == 0 {
		return list
	}
	return slices.DeleteFunc(list, func(t trackedThread) bool { return t.threadID == threadID })
}

func hasTrackedThread(list []trackedThread, threadID string) bool {
	return slices.ContainsFunc(list, func(t trackedThread) bool { return t.threadID == threadID })
}

// inspectDeletedCommentEvent distinguishes a root thread deletion (prune=true)
// from a reply deletion on a surviving open thread (refresh the thread if the
// newest remaining message is still actionable, or prune if it is now resolved
// or answered by an agent).
func inspectDeletedCommentEvent(ce streamCommentEvent, includeAgent bool) (prune bool, surviving trackedThread, hasSurviving bool) {
	if len(ce.Thread) == 0 || string(ce.Thread) == "null" || ce.CommentID == "" || ce.CommentID == ce.ID {
		return true, trackedThread{}, false
	}
	var thread struct {
		ID      string          `json:"id"`
		Status  string          `json:"status"`
		Author  streamPrincipal `json:"author"`
		Replies []struct {
			ID     string          `json:"id"`
			Author streamPrincipal `json:"author"`
		} `json:"replies"`
	}
	if json.Unmarshal(ce.Thread, &thread) != nil || thread.Status == "resolved" {
		return true, trackedThread{}, false
	}
	latestAuthor := thread.Author
	latestID := thread.ID
	if len(thread.Replies) > 0 {
		last := thread.Replies[len(thread.Replies)-1]
		latestAuthor = last.Author
		latestID = last.ID
	}
	if !includeAgent && latestAuthor.isAgent() {
		return true, trackedThread{}, false
	}
	return false, trackedThread{
		raw:       ce.Thread,
		threadID:  thread.ID,
		commentID: latestID,
		action:    "deleted",
	}, true
}

func filterNewDecisions(decisions []json.RawMessage, seen map[string]bool) []json.RawMessage {
	var fresh []json.RawMessage
	for _, raw := range decisions {
		var d struct {
			ID        string    `json:"id"`
			Decision  *string   `json:"decision"`
			DecidedAt time.Time `json:"decided_at"`
		}
		if json.Unmarshal(raw, &d) != nil || d.Decision == nil {
			continue
		}
		key := fmt.Sprintf("%s|%s|%s", d.ID, *d.Decision, d.DecidedAt.UTC().Format(time.RFC3339Nano))
		if seen[key] {
			continue
		}
		seen[key] = true
		fresh = append(fresh, raw)
	}
	return fresh
}

type streamThreadSummary struct {
	ID      string          `json:"id"`
	Status  string          `json:"status"`
	Author  streamPrincipal `json:"author"`
	Replies []struct {
		ID     string          `json:"id"`
		Author streamPrincipal `json:"author"`
	} `json:"replies"`
}

func resolveStreamThreadMessage(thread streamThreadSummary, requestedCommentID string) (string, streamPrincipal) {
	if requestedCommentID != "" && requestedCommentID != thread.ID {
		for _, rep := range thread.Replies {
			if rep.ID == requestedCommentID {
				return rep.ID, rep.Author
			}
		}
		return requestedCommentID, thread.Author
	}
	if requestedCommentID == "" && len(thread.Replies) > 0 {
		last := thread.Replies[len(thread.Replies)-1]
		return last.ID, last.Author
	}
	return thread.ID, thread.Author
}

func isActionableCommentEventAction(action string) bool {
	switch action {
	case "", "created", "replied", "updated", "reopened":
		return true
	default:
		return false
	}
}

func actionableThreadFromStreamEvent(ev streamEvent, includeAgent bool) (trackedThread, bool) {
	if !includeAgent && ev.UpdatedBy != nil && ev.UpdatedBy.isAgent() {
		return trackedThread{}, false
	}
	var ce streamCommentEvent
	if len(ev.Data) == 0 || json.Unmarshal(ev.Data, &ce) != nil || len(ce.Thread) == 0 || string(ce.Thread) == "null" {
		return trackedThread{}, false
	}
	if !isActionableCommentEventAction(ce.Action) {
		return trackedThread{}, false
	}
	var thread streamThreadSummary
	if json.Unmarshal(ce.Thread, &thread) != nil || thread.Status == "resolved" {
		return trackedThread{}, false
	}
	commentID, author := resolveStreamThreadMessage(thread, ce.CommentID)
	// For "reopened", trust ev.UpdatedBy (checked above) so a human reopening
	// an agent-authored thread is never silently dropped.
	if !includeAgent && ce.Action != "reopened" && ev.UpdatedBy == nil && author.isAgent() {
		return trackedThread{}, false
	}
	return trackedThread{
		raw:       ce.Thread,
		threadID:  thread.ID,
		commentID: commentID,
		action:    ce.Action,
	}, true
}

func upsertTrackedThread(list []trackedThread, tt trackedThread) []trackedThread {
	if tt.threadID == "" {
		return append(list, tt)
	}
	idx := slices.IndexFunc(list, func(existing trackedThread) bool { return existing.threadID == tt.threadID })
	if idx >= 0 {
		list[idx] = tt
		return list
	}
	return append(list, tt)
}

func upsertRawThread(list []json.RawMessage, raw json.RawMessage) []json.RawMessage {
	id := rawObjectID(raw)
	if id == "" {
		return append(list, raw)
	}
	idx := slices.IndexFunc(list, func(existing json.RawMessage) bool { return rawObjectID(existing) == id })
	if idx >= 0 {
		list[idx] = raw
		return list
	}
	return append(list, raw)
}

func rawObjectID(raw json.RawMessage) string {
	var o struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &o) != nil {
		return ""
	}
	return o.ID
}

func firstThreadID(threads []json.RawMessage) string {
	if len(threads) == 0 {
		return ""
	}
	return rawObjectID(threads[0])
}

func fetchPendingHumanThreads(ctx context.Context, cl *Client, docID string, includeAgent bool) ([]trackedThread, error) {
	var comments struct{ Items []json.RawMessage }
	if err := getJSONContext(ctx, cl, apiPath("/v1/documents/%s/comments", docID)+"?status=open", &comments); err != nil {
		return nil, err
	}
	var out []trackedThread
	for _, raw := range comments.Items {
		var thread struct {
			ID      string          `json:"id"`
			Author  streamPrincipal `json:"author"`
			Replies []struct {
				ID     string          `json:"id"`
				Author streamPrincipal `json:"author"`
			} `json:"replies"`
		}
		if json.Unmarshal(raw, &thread) != nil {
			continue
		}
		latest := thread.Author
		latestID := thread.ID
		if len(thread.Replies) > 0 {
			last := thread.Replies[len(thread.Replies)-1]
			latest = last.Author
			latestID = last.ID
		}
		if !includeAgent && latest.isAgent() {
			continue
		}
		out = append(out, trackedThread{raw: raw, threadID: thread.ID, commentID: latestID})
	}
	return out, nil
}

func fetchCurrentDecisions(ctx context.Context, cl *Client, docID string, includeAgent bool) ([]json.RawMessage, error) {
	var approvals struct{ Items []json.RawMessage }
	if err := getJSONContext(ctx, cl, apiPath("/v1/documents/%s/approvals", docID), &approvals); err != nil {
		return nil, err
	}
	var out []json.RawMessage
	for _, raw := range approvals.Items {
		var d waitDecision
		if json.Unmarshal(raw, &d) == nil && d.Decision != nil {
			if !includeAgent && d.Approver.isAgent() {
				continue
			}
			out = append(out, raw)
		}
	}
	return out, nil
}

// cleanAgentTag suffixes a principal name with [agent] (or [agent: <name>])
// for compact CLI output when the actor is an agent acting via MCP/CLI.
func cleanAgentTag(name string, m map[string]any) string {
	if m == nil {
		return name
	}
	t, _ := m["type"].(string)
	if t != "user" {
		return name
	}
	agent, _ := m["agent"].(bool)
	via, _ := m["via"].(string)
	isAgent := agent || via == "cli" || via == "mcp"
	if !isAgent || strings.Contains(name, "[agent") {
		return name
	}
	if agentName, _ := m["agent_name"].(string); strings.TrimSpace(agentName) != "" {
		return fmt.Sprintf("%s [agent: %s]", name, strings.TrimSpace(agentName))
	}
	return name + " [agent]"
}
