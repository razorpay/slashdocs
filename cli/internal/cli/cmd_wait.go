package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

// waitPoll is how often wait reads the comments and the decisions when falling
// back to polling (strictly for --local or a legacy server without live streams).
var waitPoll = 10 * time.Second

// maxMine is how many of its own messages on a document the CLI remembers.
const maxMine = 500

type waitMessage struct {
	ID        string          `json:"id"`
	Author    streamPrincipal `json:"author"`
	CreatedAt time.Time       `json:"created_at"`
}

type waitThread struct {
	waitMessage
	Replies []waitMessage `json:"replies"`
}

type waitDecision struct {
	Decision  *string         `json:"decision"`
	Approver  streamPrincipal `json:"approver"`
	DecidedAt time.Time       `json:"decided_at"`
}

// feedback is what people gave on a document after a time: the open threads
// with a new message, and the decisions on its current content.
type feedback struct {
	threads, decisions []json.RawMessage
	// openByID holds the latest snapshot of all open threads returned by the
	// server so pushed edit/reopen events are cross-checked against live state.
	openByID map[string]json.RawMessage
	// latest is the time of the newest message or decision in it.
	latest time.Time
}

func waitCmd(g *globals, out io.Writer) *cobra.Command {
	var settle, timeout time.Duration
	cmd := &cobra.Command{
		Use:   "wait <doc_id>",
		Short: "Wait for people to comment on or decide about a document",
		Long: `Wait for people to give feedback on a document, and print it.

wait subscribes to live push events over WebSocket (falling back to SSE, and
polling only if the server does not support live streams). While waiting, it
publishes live agent presence on the document so human readers know an agent is
watching for their comments.

wait returns the open threads that got a new human message, when no new message
came for the --settle time. Thus a reviewer can finish a batch of comments
first. An approval or a rejection of the current content returns at once.

A message counts when it is newer than the feedback that the last wait gave,
and when it was written by a person (not by an agent via MCP or CLI). Thus a
person who reviews in the browser as the same user as the CLI gives feedback
too. The first wait on a document counts the messages after its start, so run it
right after you publish. When nothing comes before --timeout, wait prints
"No new feedback.".`,
		Example: "  slashdocs docs wait doc_123\n  slashdocs docs wait doc_123 --settle 30s --timeout 5m",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if settle < 0 {
				return usageError{errors.New("--settle must not be negative")}
			}
			if timeout < 0 {
				return usageError{errors.New("--timeout must not be negative")}
			}
			doc, start := args[0], time.Now()
			cl, err := client(g)
			if err != nil {
				return err
			}
			ctx, stopSig := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stopSig()
			return runWait(ctx, g, cl, out, doc, start, settle, timeout)
		},
	}
	cmd.Flags().DurationVar(&settle, "settle", 2*time.Minute, "return when no new message came for this time")
	cmd.Flags().DurationVar(&timeout, "timeout", 9*time.Minute, "return with no feedback after this time")
	return cmd
}

func currentReview(g *globals, doc string, fallbackStart time.Time) Review {
	_, cx, _ := currentContext(g)
	review := Review{Since: fallbackStart}
	if cx != nil {
		if r := cx.Reviews[doc]; r != nil {
			review.Mine = r.Mine
			review.LastRevision = r.LastRevision
			if !r.Since.IsZero() {
				review.Since = r.Since
			}
		}
	}
	return review
}

func runWait(ctx context.Context, g *globals, cl *Client, out io.Writer, doc string, start time.Time, settle, timeout time.Duration) error {
	waitCtx, cancel := context.WithDeadline(ctx, start.Add(timeout))
	defer cancel()

	// Check current state once before opening a live stream so already-settled
	// feedback or an existing decision returns immediately.
	f, err := readFeedback(waitCtx, cl, doc, currentReview(g, doc, start))
	if err != nil {
		if parentCtxErr := ctx.Err(); parentCtxErr != nil {
			return parentCtxErr
		}
		if waitCtx.Err() != nil {
			return printFeedback(out, g, f, false)
		}
		return err
	}
	now := time.Now()
	if done := feedbackDone(f, now, settle); done || !now.Before(start.Add(timeout)) {
		if done {
			if err := updateReview(g, doc, func(r *Review) { r.Since = f.latest }); err != nil {
				return err
			}
		}
		return printFeedback(out, g, f, done)
	}

	// Prefer zero-polling push delivery (WebSocket with SSE fallback). Fall
	// back to polling strictly when the server does not support live streams.
	if handled, err := waitViaStream(ctx, waitCtx, g, cl, out, doc, start, settle, f); handled {
		return err
	}
	if g.verbose {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs wait: server does not support live streams; falling back to polling every %s\n", waitPoll)
	}
	return waitViaPoll(ctx, waitCtx, g, cl, out, doc, start, settle, timeout)
}

func feedbackDone(f feedback, now time.Time, settle time.Duration) bool {
	return len(f.decisions) > 0 || (len(f.threads) > 0 && now.Sub(f.latest) >= settle)
}

func waitViaStream(parentCtx, waitCtx context.Context, g *globals, cl *Client, out io.Writer, doc string, start time.Time, settle time.Duration, initial feedback) (bool, error) {
	w := &streamWaiter{
		parentCtx: parentCtx,
		waitCtx:   waitCtx,
		g:         g,
		cl:        cl,
		out:       out,
		doc:       doc,
		start:     start,
		settle:    settle,
		afterRev:  -1,
		session:   randomAgentSession(),
		f:         initial,
		backoff:   time.Second,
	}
	return w.run()
}

type streamWaiter struct {
	parentCtx        context.Context
	waitCtx          context.Context
	g                *globals
	cl               *Client
	out              io.Writer
	doc              string
	currentVersionID string
	start            time.Time
	settle           time.Duration

	afterRev      int64
	session       string
	stream        documentStream
	connectedAt   time.Time
	f             feedback
	pushedThreads []json.RawMessage
	settleTimer   *time.Timer
	settleCh      <-chan time.Time
	backoff       time.Duration
	nextReconnect time.Time
}

func (w *streamWaiter) run() (bool, error) {
	defer w.stopSettle()
	w.loadCurrentVersion()
	if done, handled, err := w.initialConnect(); done {
		return handled, err
	}
	if len(w.f.threads) > 0 {
		w.resetSettle(w.settle - time.Since(w.f.latest))
	}
	if w.stream != nil {
		if done, err := w.catchUp(); done || err != nil {
			w.closeStream()
			return true, err
		}
	} else {
		w.nextReconnect = time.Now().Add(w.backoff)
	}
	for {
		if w.stream == nil {
			if done, handled, err := w.reconnectStep(); done {
				return handled, err
			}
			continue
		}
		if done, err := w.waitConnectedStep(); done {
			return true, err
		}
	}
}

func (w *streamWaiter) loadCurrentVersion() {
	var docMeta struct {
		CurrentVersionID string `json:"current_version_id"`
	}
	if b, err := w.cl.doContext(w.waitCtx, "GET", apiPath("/v1/documents/%s", w.doc), nil, ""); err == nil {
		_ = json.Unmarshal(b, &docMeta)
		w.currentVersionID = docMeta.CurrentVersionID
	}
}

func (w *streamWaiter) initialConnect() (done, handled bool, err error) {
	// Open the initial stream at the live edge (afterRev = -1) because initial
	// readFeedback + post-connect catchUp already cover everything before now.
	// Reconnects within this wait invocation pass the highest seen afterRev.
	stream, err := openDocumentStream(w.waitCtx, w.cl, w.doc, w.currentVersionID, w.session, w.afterRev, "watching", "")
	if err != nil {
		return w.handleInitialConnectError(err)
	}
	if w.g.verbose {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs wait: connected via %s (doc=%s)\n", stream.Transport(), w.doc)
	}
	w.stream = stream
	w.connectedAt = time.Now()
	return false, false, nil
}

func (w *streamWaiter) handleInitialConnectError(err error) (done, handled bool, retErr error) {
	if errors.Is(err, errStreamUnsupported) {
		return true, false, nil
	}
	if errors.Is(err, errStreamRefused) {
		return true, true, err
	}
	if w.parentCtx.Err() != nil {
		return true, true, w.parentCtx.Err()
	}
	if w.waitCtx.Err() != nil {
		return true, true, printFeedback(w.out, w.g, w.f, false)
	}
	// Transient initial error: retry inside the reconnect loop below rather
	// than degrading to polling.
	if w.g.verbose {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs wait: initial stream connect failed (%v); retrying\n", err)
	}
	w.stream = nil
	return false, false, nil
}

func (w *streamWaiter) closeStream() {
	if w.stream != nil {
		w.stream.Close()
		w.stream = nil
	}
}

func (w *streamWaiter) resetSettle(d time.Duration) {
	if d < 0 {
		d = 0
	}
	if w.settleTimer == nil {
		w.settleTimer = time.NewTimer(d)
	} else {
		if !w.settleTimer.Stop() {
			select {
			case <-w.settleTimer.C:
			default:
			}
		}
		w.settleTimer.Reset(d)
	}
	w.settleCh = w.settleTimer.C
}

func (w *streamWaiter) stopSettle() {
	if w.settleTimer != nil {
		w.settleTimer.Stop()
	}
	w.settleCh = nil
}

func (w *streamWaiter) mergePushedThreads() {
	// Include any pushed edited/reopened threads that may have older
	// CreatedAt timestamps than review.Since — ONLY if they are not
	// already in f.threads and are still open in the latest snapshot.
	for _, raw := range w.pushedThreads {
		id := rawObjectID(raw)
		if id == "" || hasRawObjectID(w.f.threads, id) {
			continue
		}
		if w.f.openByID != nil {
			fresh, stillOpen := w.f.openByID[id]
			if !stillOpen {
				continue
			}
			w.f.threads = append(w.f.threads, fresh)
		} else {
			w.f.threads = append(w.f.threads, raw)
		}
	}
}

func (w *streamWaiter) finish(done bool) error {
	w.closeStream()
	if done {
		w.mergePushedThreads()
		latest := w.f.latest
		if latest.IsZero() && len(w.f.threads) > 0 {
			latest = time.Now()
		}
		if err := updateReview(w.g, w.doc, func(r *Review) {
			if !latest.IsZero() {
				r.Since = latest
			}
			if w.afterRev > 0 && w.afterRev > r.LastRevision {
				r.LastRevision = w.afterRev
			}
		}); err != nil {
			return err
		}
	}
	return printFeedback(w.out, w.g, w.f, done)
}

func (w *streamWaiter) handleReadFeedbackError(err error, retryAfter time.Duration) (done bool, retErr error) {
	if w.parentCtx.Err() != nil {
		w.closeStream()
		return true, w.parentCtx.Err()
	}
	if w.waitCtx.Err() != nil {
		return true, w.finish(false)
	}
	if retryAfter > 0 {
		w.resetSettle(retryAfter)
		return false, nil
	}
	return false, err
}

func (w *streamWaiter) catchUp() (bool, error) {
	refreshed, err := readFeedback(w.waitCtx, w.cl, w.doc, currentReview(w.g, w.doc, w.start))
	if err != nil {
		return w.handleReadFeedbackError(err, 0)
	}
	prevLatest := w.f.latest
	w.f = refreshed
	if w.f.latest.IsZero() && len(w.pushedThreads) > 0 {
		w.f.latest = prevLatest
	}
	now := time.Now()
	if feedbackDone(w.f, now, w.settle) {
		return true, w.finish(true)
	}
	if len(w.f.threads) > 0 {
		w.resetSettle(w.settle - now.Sub(w.f.latest))
	}
	return false, nil
}

func (w *streamWaiter) handleSettleFired(retryAfter time.Duration) (bool, error) {
	w.settleCh = nil
	refreshed, err := readFeedback(w.waitCtx, w.cl, w.doc, currentReview(w.g, w.doc, w.start))
	if err != nil {
		return w.handleReadFeedbackError(err, retryAfter)
	}
	w.f = refreshed
	w.pushedThreads = filterStillOpen(w.pushedThreads, w.f.openByID)
	if feedbackDone(w.f, time.Now(), w.settle) || (len(w.f.threads) == 0 && len(w.pushedThreads) > 0) {
		return true, w.finish(true)
	}
	if len(w.f.threads) > 0 {
		w.resetSettle(w.settle - time.Since(w.f.latest))
	}
	return false, nil
}

func (w *streamWaiter) reconnectStep() (done, handled bool, err error) {
	// Retry transient connection failures with backoff while keeping
	// settleCh live so an already-collected review never stalls. Keep
	// nextReconnect fixed across settleCh retries so settleCh cannot
	// starve stream reconnection when backoff >= 2s.
	if w.nextReconnect.IsZero() {
		w.nextReconnect = time.Now().Add(w.backoff)
	}
	waitFor := max(time.Until(w.nextReconnect), 0)
	reconnectTimer := time.NewTimer(waitFor)
	select {
	case <-w.waitCtx.Done():
		reconnectTimer.Stop()
		if w.parentCtx.Err() != nil {
			return true, true, w.parentCtx.Err()
		}
		return true, true, w.finish(false)
	case <-w.settleCh:
		reconnectTimer.Stop()
		done, err := w.handleSettleFired(max(time.Second, w.backoff))
		return done, true, err
	case <-reconnectTimer.C:
		w.backoff = min(w.backoff*2, 15*time.Second)
	}
	return w.dialReconnectedStream()
}

func (w *streamWaiter) dialReconnectedStream() (done, handled bool, err error) {
	reconnected, err := openDocumentStream(w.waitCtx, w.cl, w.doc, w.currentVersionID, w.session, w.afterRev, "watching", "")
	if err != nil {
		if errors.Is(err, errStreamUnsupported) {
			return true, false, nil
		}
		if errors.Is(err, errStreamRefused) {
			return true, true, err
		}
		w.nextReconnect = time.Now().Add(w.backoff)
		if w.g.verbose && w.waitCtx.Err() == nil {
			_, _ = fmt.Fprintf(os.Stderr, "slashdocs wait: reconnect failed (%v); retrying in %s\n", err, w.backoff)
		}
		return false, false, nil
	}
	w.connectedAt = time.Now()
	w.nextReconnect = time.Time{}
	if w.g.verbose {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs wait: reconnected via %s (doc=%s after_rev=%d)\n", reconnected.Transport(), w.doc, w.afterRev)
	}
	w.stream = reconnected
	if done, err := w.catchUp(); done {
		return true, true, err
	}
	// Transient REST catch-up error right after reconnect: keep streaming
	// instead of aborting wait.
	return false, false, nil
}

func (w *streamWaiter) waitConnectedStep() (bool, error) {
	select {
	case <-w.waitCtx.Done():
		if w.parentCtx.Err() != nil {
			w.closeStream()
			return true, w.parentCtx.Err()
		}
		return true, w.finish(false)
	case <-w.settleCh:
		return w.handleSettleFired(time.Second)
	case ev, ok := <-w.stream.Events():
		if !ok {
			return w.handleStreamClosed()
		}
		return w.handleStreamEvent(ev)
	}
}

func (w *streamWaiter) handleStreamClosed() (bool, error) {
	streamErr := w.stream.Err()
	w.closeStream()
	if time.Since(w.connectedAt) >= 10*time.Second {
		w.backoff = time.Second
	}
	w.nextReconnect = time.Now().Add(w.backoff)
	if errors.Is(streamErr, errStreamRefused) {
		return true, streamErr
	}
	if w.parentCtx.Err() != nil {
		return true, w.parentCtx.Err()
	}
	if w.waitCtx.Err() != nil {
		return true, w.finish(false)
	}
	if w.g.verbose {
		_, _ = fmt.Fprintf(os.Stderr, "slashdocs wait: stream closed (%v); reconnecting in %s\n", streamErr, w.backoff)
	}
	return false, nil
}

func (w *streamWaiter) handleStreamEvent(ev streamEvent) (bool, error) {
	if ev.Revision > 0 && ev.Revision > w.afterRev {
		w.afterRev = ev.Revision
	}
	switch ev.Kind {
	case "comments":
		return w.handleCommentEvent(ev)
	case "approvals":
		return w.handleApprovalEvent(ev)
	default:
		return false, nil
	}
}

func (w *streamWaiter) pruneThread(id string) {
	w.pushedThreads = removeRawObjectID(w.pushedThreads, id)
	w.f.threads = removeRawObjectID(w.f.threads, id)
	if len(w.pushedThreads) == 0 && len(w.f.threads) == 0 {
		w.f.latest = time.Time{}
		w.stopSettle()
	}
}

func (w *streamWaiter) handleNonActionableCommentEvent(ev streamEvent) bool {
	// Drop threads that were resolved, root-deleted, or answered by an agent
	// before the settle window finished so we never resurrect them. Deleting
	// a reply on a surviving human thread refreshes it.
	var ce streamCommentEvent
	if len(ev.Data) == 0 || json.Unmarshal(ev.Data, &ce) != nil || ce.ID == "" {
		return false
	}
	if ce.Action == "deleted" {
		prune, surviving, hasSurviving := inspectDeletedCommentEvent(ce, false)
		if prune {
			w.pruneThread(ce.ID)
		} else if hasSurviving {
			if hasRawObjectID(w.pushedThreads, ce.ID) {
				w.pushedThreads = upsertRawThread(w.pushedThreads, surviving.raw)
			}
			if hasRawObjectID(w.f.threads, ce.ID) {
				w.f.threads = upsertRawThread(w.f.threads, surviving.raw)
			}
		}
		return true
	}
	if ce.Action == "resolved" || (ev.UpdatedBy != nil && ev.UpdatedBy.isAgent() && ce.Action == "replied") {
		w.pruneThread(ce.ID)
		return true
	}
	return false
}

func (w *streamWaiter) handleCommentEvent(ev streamEvent) (bool, error) {
	if w.handleNonActionableCommentEvent(ev) {
		return false, nil
	}
	if ev.UpdatedBy != nil && ev.UpdatedBy.isAgent() {
		return false, nil
	}
	tt, actionable := actionableThreadFromStreamEvent(ev, false)
	if !actionable {
		return false, nil
	}
	w.pushedThreads = upsertRawThread(w.pushedThreads, tt.raw)
	w.f.latest = maxTime(w.f.latest, time.Now())
	if w.settle <= 0 {
		return w.finishImmediateComment()
	}
	// Reset settle timer without firing redundant REST GETs on
	// every incoming comment; readFeedback runs once settle fires.
	w.resetSettle(w.settle)
	return false, nil
}

func (w *streamWaiter) finishImmediateComment() (bool, error) {
	refreshed, err := readFeedback(w.waitCtx, w.cl, w.doc, currentReview(w.g, w.doc, w.start))
	if err != nil {
		// Transient REST error: retry shortly instead of finishing
		// against a stale pre-event openByID snapshot.
		return w.handleReadFeedbackError(err, time.Second)
	}
	w.f = refreshed
	w.pushedThreads = filterStillOpen(w.pushedThreads, w.f.openByID)
	if len(w.f.threads) == 0 && len(w.f.decisions) == 0 && len(w.pushedThreads) == 0 {
		w.f.latest = time.Time{}
		return false, nil
	}
	return true, w.finish(true)
}

func (w *streamWaiter) handleApprovalEvent(ev streamEvent) (bool, error) {
	if ev.UpdatedBy != nil && ev.UpdatedBy.isAgent() {
		return false, nil
	}
	// Approvals return immediately on real decisions.
	if !isActionableStreamApproval(ev) {
		return false, nil
	}
	refreshed, err := readFeedback(w.waitCtx, w.cl, w.doc, currentReview(w.g, w.doc, w.start))
	if err != nil {
		return w.handleReadFeedbackError(err, time.Second)
	}
	w.f = refreshed
	now := time.Now()
	if feedbackDone(w.f, now, w.settle) {
		return true, w.finish(true)
	}
	if len(w.f.threads) > 0 {
		w.resetSettle(w.settle - now.Sub(w.f.latest))
	}
	return false, nil
}

func waitViaPoll(parentCtx, waitCtx context.Context, g *globals, cl *Client, out io.Writer, doc string, start time.Time, settle, timeout time.Duration) error {
	var last feedback
	for {
		// The review is read again each time, as the agent can reply
		// while wait runs in the background.
		f, err := readFeedback(waitCtx, cl, doc, currentReview(g, doc, start))
		if err != nil {
			if parentCtx.Err() != nil {
				return parentCtx.Err()
			}
			if waitCtx.Err() != nil {
				return printFeedback(out, g, last, false)
			}
			return err
		}
		last = f
		now := time.Now()
		done := feedbackDone(f, now, settle)
		if done {
			if err := updateReview(g, doc, func(r *Review) { r.Since = f.latest }); err != nil {
				return err
			}
		}
		if done || now.Sub(start) >= timeout {
			return printFeedback(out, g, f, done)
		}
		select {
		case <-waitCtx.Done():
			if parentCtx.Err() != nil {
				return parentCtx.Err()
			}
			return printFeedback(out, g, f, false)
		case <-time.After(min(waitPoll, timeout-now.Sub(start))):
		}
	}
}

func getJSONContext(ctx context.Context, cl *Client, path string, v any) error {
	b, err := cl.doContext(ctx, "GET", path, nil, "")
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// readFeedback reads the feedback on a document that is newer than the
// review, in messages written by a person (not an agent or this CLI).
func readFeedback(ctx context.Context, cl *Client, docID string, review Review) (feedback, error) {
	var f feedback
	var comments, approvals struct{ Items []json.RawMessage }
	if err := getJSONContext(ctx, cl, apiPath("/v1/documents/%s/comments", docID)+"?status=open", &comments); err != nil {
		return f, err
	}
	if err := getJSONContext(ctx, cl, apiPath("/v1/documents/%s/approvals", docID), &approvals); err != nil {
		// Local mode (slashdocs --local) returns 501 for approvals; treat as no decisions.
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotImplemented {
			return f, err
		}
	}
	f.openByID = make(map[string]json.RawMessage, len(comments.Items))
	if err := filterFeedbackComments(&f, comments.Items, review); err != nil {
		return f, err
	}
	if err := filterFeedbackApprovals(&f, approvals.Items, review); err != nil {
		return f, err
	}
	return f, nil
}

func filterFeedbackComments(f *feedback, items []json.RawMessage, review Review) error {
	for _, raw := range items {
		var t waitThread
		if err := json.Unmarshal(raw, &t); err != nil {
			return err
		}
		if t.ID != "" {
			f.openByID[t.ID] = raw
		}
		// Skip threads whose newest message was already written by an agent
		// (via MCP or CLI), unless it was only recorded in legacy review.Mine
		// where the human wrote the newest message before the CLI replied.
		if len(t.Replies) > 0 && t.Replies[len(t.Replies)-1].Author.isAgent() {
			continue
		}
		if threadHasNewHumanMessage(f, t, review) {
			f.threads = append(f.threads, raw)
		}
	}
	return nil
}

func threadHasNewHumanMessage(f *feedback, t waitThread, review Review) bool {
	counted := false
	for _, m := range append(t.Replies, t.waitMessage) {
		if !m.Author.isAgent() && !slices.Contains(review.Mine, m.ID) && m.CreatedAt.After(review.Since) {
			f.latest = maxTime(f.latest, m.CreatedAt)
			counted = true
		}
	}
	return counted
}

func filterFeedbackApprovals(f *feedback, items []json.RawMessage, review Review) error {
	for _, raw := range items {
		var d waitDecision
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
		if d.Decision != nil && !d.Approver.isAgent() && d.DecidedAt.After(review.Since) {
			f.latest = maxTime(f.latest, d.DecidedAt)
			f.decisions = append(f.decisions, raw)
		}
	}
	return nil
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func hasRawObjectID(list []json.RawMessage, id string) bool {
	return slices.ContainsFunc(list, func(raw json.RawMessage) bool { return rawObjectID(raw) == id })
}

func removeRawObjectID(list []json.RawMessage, id string) []json.RawMessage {
	if id == "" || len(list) == 0 {
		return list
	}
	return slices.DeleteFunc(list, func(raw json.RawMessage) bool { return rawObjectID(raw) == id })
}

func filterStillOpen(list []json.RawMessage, openByID map[string]json.RawMessage) []json.RawMessage {
	if openByID == nil || len(list) == 0 {
		return list
	}
	out := list[:0]
	for _, raw := range list {
		id := rawObjectID(raw)
		if fresh, ok := openByID[id]; ok {
			out = append(out, fresh)
		}
	}
	return out
}

// mine passes on the response of a message that the CLI wrote on a document,
// and keeps its id, so that wait does not give it as feedback.
func mine(g *globals, docID string) func([]byte, error) ([]byte, error) {
	return func(b []byte, err error) ([]byte, error) {
		var m waitMessage
		if err != nil || json.Unmarshal(b, &m) != nil || m.ID == "" {
			return b, err
		}
		return b, updateReview(g, docID, func(r *Review) {
			r.Mine = append(r.Mine, m.ID)
			r.Mine = r.Mine[max(0, len(r.Mine)-maxMine):]
		})
	}
}

// updateReview changes the review of a document in the current context.
func updateReview(g *globals, docID string, change func(*Review)) error {
	return withConfigLock(func() error {
		name, cx, cfg, err := currentContextE(g)
		if err != nil || name == "" {
			return err
		}
		if cx.Reviews == nil {
			cx.Reviews = map[string]*Review{}
		}
		if cx.Reviews[docID] == nil {
			cx.Reviews[docID] = &Review{}
		}
		change(cx.Reviews[docID])
		cfg.Contexts[name] = cx
		return saveConfig(cfg)
	})
}

// printFeedback prints the threads and the decisions when wait is done, or
// else why nothing came.
func printFeedback(out io.Writer, g *globals, f feedback, done bool) error {
	inProgress := !done && !f.latest.IsZero()
	if !done {
		f.threads, f.decisions = nil, nil
	}
	if g.json {
		res := map[string]any{
			"items":     append([]json.RawMessage{}, f.threads...),
			"decisions": append([]json.RawMessage{}, f.decisions...),
		}
		if inProgress {
			res["in_progress"] = true
		}
		return renderValue(out, g, res)
	}
	switch {
	case done:
		return renderValue(out, g, map[string]any{"items": append(f.threads, f.decisions...)})
	case !inProgress:
		return message(out, g, "No new feedback.")
	}
	return message(out, g, "A review is in progress: run wait again.")
}
