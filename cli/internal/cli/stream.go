package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

var (
	// errStreamUnsupported means the target server explicitly does not expose
	// a live document event stream (e.g. --local or a legacy mock). Callers may
	// fall back to polling ONLY when this sentinel is returned.
	errStreamUnsupported = errors.New("live event stream unsupported by server")
	// errStreamRefused means the server explicitly rejected the stream due to
	// authentication or revoked document access (401/403/404).
	errStreamRefused = errors.New("live event stream refused")
)

const (
	wsPingInterval         = 30 * time.Second
	wsPingTimeout          = 10 * time.Second
	ssePresenceHeartbeat   = 20 * time.Second
	sseReadLivenessTimeout = 60 * time.Second
)

// streamRefusedError wraps both errStreamRefused and an *APIError so callers
// can stop reconnecting AND ExitCode maps 401/403 -> 3 and 404 -> 4.
type streamRefusedError struct {
	api *APIError
}

func (e streamRefusedError) Error() string { return e.api.Error() }
func (e streamRefusedError) Unwrap() []error {
	return []error{errStreamRefused, e.api}
}

func refusedStatusError(status int, msg string) error {
	if msg == "" {
		msg = http.StatusText(status)
	}
	return streamRefusedError{api: &APIError{Status: status, Message: msg}}
}

// streamPrincipal mirrors the server's principal JSON shape.
type streamPrincipal struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Email     string `json:"email,omitempty"`
	Name      string `json:"name,omitempty"`
	Agent     bool   `json:"agent,omitempty"`
	Via       string `json:"via,omitempty"`
	AgentName string `json:"agent_name,omitempty"`
}

func (p streamPrincipal) isAgent() bool {
	return p.Agent || p.Type == "service_account" || p.Via == "cli" || p.Via == "mcp" || p.Via == "service_account"
}

type streamEvent struct {
	DocumentID string           `json:"document_id"`
	Revision   int64            `json:"revision"`
	Kind       string           `json:"kind"`
	Data       json.RawMessage  `json:"data,omitempty"`
	UpdatedAt  string           `json:"updated_at,omitempty"`
	UpdatedBy  *streamPrincipal `json:"updated_by,omitempty"`
}

type wsLiveEnvelope struct {
	ID    int64       `json:"id,omitempty"`
	Event streamEvent `json:"event"`
}

type streamCommentEvent struct {
	ID        string          `json:"id"`
	Action    string          `json:"action,omitempty"`
	CommentID string          `json:"comment_id,omitempty"`
	Thread    json.RawMessage `json:"thread,omitempty"`
}

type streamApprovalEvent struct {
	Action     string           `json:"action,omitempty"`
	ApprovalID string           `json:"approval_id,omitempty"`
	Decision   string           `json:"decision,omitempty"`
	Note       string           `json:"note,omitempty"`
	Approver   *streamPrincipal `json:"approver,omitempty"`
}

// documentStream is a live push subscription to one slashdocs document,
// backed by WebSocket (/v1/documents/{id}/live) with SSE fallback
// (/v1/documents/{id}/kv/events).
type documentStream interface {
	Transport() string
	Events() <-chan streamEvent
	Err() error
	SetStatus(ctx context.Context, status, threadID string)
	Close()
}

func randomAgentSession() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return "agent_" + hex.EncodeToString(raw[:])
}

func (c *Client) streamHTTPClient() (*http.Client, func()) {
	base := c.HTTP
	if base == nil || base == apiHTTPClient {
		return streamHTTPClient, func() {}
	}
	clone := *base
	clone.Timeout = 0
	cleanup := func() {}
	if tr, ok := base.Transport.(*http.Transport); ok && tr != nil {
		trClone := tr.Clone()
		trClone.ResponseHeaderTimeout = 15 * time.Second
		clone.Transport = trClone
		cleanup = trClone.CloseIdleConnections
	}
	return &clone, cleanup
}

// openDocumentStream connects to the server's push event stream over WebSocket
// first, falling back to SSE if WebSocket upgrade is unavailable. Transient
// network or 5xx errors are returned as-is (NOT errStreamUnsupported) so
// callers retry with backoff instead of degrading to polling or aborting.
func openDocumentStream(ctx context.Context, cl *Client, docID, versionID, session string, afterRevision int64, status, threadID string) (documentStream, error) {
	if session == "" {
		session = randomAgentSession()
	}
	if status == "" {
		status = "watching"
	}
	ws, err := dialDocumentWebSocket(ctx, cl, docID, versionID, session, afterRevision, status, threadID)
	if err == nil {
		return ws, nil
	}
	if errors.Is(err, errStreamRefused) || ctx.Err() != nil {
		return nil, err
	}
	// Fall back to SSE when a proxy or server rejects WebSocket upgrade.
	sse, sseErr := dialDocumentSSE(ctx, cl, docID, versionID, session, afterRevision, status, threadID)
	if sseErr == nil {
		return sse, nil
	}
	if errors.Is(sseErr, errStreamRefused) {
		return nil, sseErr
	}
	if errors.Is(sseErr, errStreamUnsupported) && errors.Is(err, errStreamUnsupported) {
		return nil, errStreamUnsupported
	}
	if errors.Is(sseErr, errStreamUnsupported) {
		// WS failed with a non-unsupported error (e.g. 400 upgrade rejected by
		// proxy) and SSE is unsupported -> report unsupported if WS was also an
		// HTTP 4xx upgrade rejection, else return the transient transport error.
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 {
			return nil, errStreamUnsupported
		}
		return nil, err
	}
	return nil, sseErr
}

type wsDocumentStream struct {
	conn      *websocket.Conn
	versionID string
	events    chan streamEvent
	cancel    context.CancelFunc
	done      chan struct{}
	cleanup   func()
	writeMu   sync.Mutex
	closed    bool
	errMu     sync.Mutex
	err       error
	closeOnce sync.Once
}

func buildDocumentWebSocketURL(cl *Client, docID, session string, afterRevision int64) (string, error) {
	u, err := url.Parse(cl.baseURL() + apiPath("/v1/documents/%s/live", docID))
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return "", errStreamUnsupported
	}
	q := u.Query()
	q.Set("session", session)
	if afterRevision >= 0 {
		q.Set("after_revision", strconv.FormatInt(afterRevision, 10))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func classifyWSDialError(resp *http.Response, err error) error {
	if resp == nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return refusedStatusError(resp.StatusCode, "")
	case http.StatusNotFound:
		if strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
			return refusedStatusError(resp.StatusCode, "document not found")
		}
		return errStreamUnsupported
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return errStreamUnsupported
	default:
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return &APIError{Status: resp.StatusCode, Message: err.Error()}
		}
		return err
	}
}

func dialDocumentWebSocket(ctx context.Context, cl *Client, docID, versionID, session string, afterRevision int64, status, threadID string) (*wsDocumentStream, error) {
	wsURL, err := buildDocumentWebSocketURL(cl, docID, session, afterRevision)
	if err != nil {
		return nil, err
	}
	headers := http.Header{}
	if cl.Token != "" {
		headers.Set("Authorization", "Bearer "+cl.Token)
	}
	if cl.AgentName != "" {
		headers.Set("X-Slashdocs-Agent-Name", cl.AgentName)
	}
	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	defer dialCancel()

	httpClient, cleanup := cl.streamHTTPClient()
	conn, resp, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: httpClient,
		HTTPHeader: headers,
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		cleanup()
		return nil, classifyWSDialError(resp, err)
	}
	conn.SetReadLimit(4 << 20)

	streamCtx, cancel := context.WithCancel(ctx)
	s := &wsDocumentStream{
		conn:      conn,
		versionID: versionID,
		events:    make(chan streamEvent, 64),
		cancel:    cancel,
		done:      make(chan struct{}),
		cleanup:   cleanup,
	}
	// Announce initial agent presence immediately so human viewers see the agent live.
	s.SetStatus(streamCtx, status, threadID)
	go s.readLoop(streamCtx)
	go s.pingLoop(streamCtx)
	return s, nil
}

func (s *wsDocumentStream) pingLoop(ctx context.Context) {
	ticker := time.NewTicker(wsPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, wsPingTimeout)
			err := s.conn.Ping(pingCtx)
			cancel()
			if err != nil && ctx.Err() == nil {
				s.setErr(fmt.Errorf("websocket keepalive failed: %w", err))
				s.cancel()
				_ = s.conn.CloseNow()
				return
			}
		}
	}
}

func (s *wsDocumentStream) readLoop(ctx context.Context) {
	defer close(s.done)
	defer close(s.events)
	for {
		var env wsLiveEnvelope
		err := wsjson.Read(ctx, s.conn, &env)
		if err != nil {
			var ce websocket.CloseError
			if errors.As(err, &ce) && ce.Code >= 4400 && ce.Code < 4500 {
				httpStatus := int(ce.Code - 4000)
				s.setErr(refusedStatusError(httpStatus, ce.Reason))
			} else if ctx.Err() == nil {
				s.setErr(err)
			}
			return
		}
		ev := env.Event
		if env.ID > 0 {
			ev.Revision = env.ID
		} else if ev.Kind == "presence" {
			// Un-ID'd presence snapshots carry historical DB revisions and must
			// never move a live-edge resumable cursor backward.
			ev.Revision = 0
		}
		select {
		case s.events <- ev:
		case <-ctx.Done():
			return
		}
	}
}

func (s *wsDocumentStream) setErr(err error) {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.err == nil {
		s.err = err
	}
}

func (s *wsDocumentStream) Transport() string { return "websocket" }

func (s *wsDocumentStream) Events() <-chan streamEvent { return s.events }

func (s *wsDocumentStream) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

func (s *wsDocumentStream) SetStatus(ctx context.Context, status, threadID string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed {
		return
	}
	msg := map[string]any{
		"type":         "presence",
		"version":      s.versionID,
		"agent_status": status,
	}
	if status == "working" && threadID != "" {
		msg["thread_id"] = threadID
	}
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = wsjson.Write(writeCtx, s.conn, msg)
}

func (s *wsDocumentStream) Close() {
	s.closeOnce.Do(func() {
		s.writeMu.Lock()
		s.closed = true
		writeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = wsjson.Write(writeCtx, s.conn, map[string]any{"type": "left"})
		cancel()
		s.cancel()
		_ = s.conn.Close(websocket.StatusNormalClosure, "")
		s.writeMu.Unlock()
		<-s.done
		if s.cleanup != nil {
			s.cleanup()
		}
	})
}

type sseDocumentStream struct {
	cl        *Client
	docID     string
	versionID string
	session   string
	body      io.ReadCloser
	events    chan streamEvent
	cancel    context.CancelFunc
	done      chan struct{}
	cleanup   func()
	stateMu   sync.Mutex
	postMu    sync.Mutex
	status    string
	threadID  string
	closed    bool
	errMu     sync.Mutex
	err       error
	closeOnce sync.Once
}

func classifySSEErrorResponse(statusCode int, ct string) error {
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return refusedStatusError(statusCode, "")
	case http.StatusNotFound:
		if strings.Contains(ct, "application/json") {
			return refusedStatusError(statusCode, "document not found")
		}
		return errStreamUnsupported
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return errStreamUnsupported
	default:
		if statusCode >= 200 && statusCode < 300 {
			return errStreamUnsupported
		}
		return &APIError{Status: statusCode, Message: http.StatusText(statusCode)}
	}
}

func dialDocumentSSE(ctx context.Context, cl *Client, docID, versionID, session string, afterRevision int64, status, threadID string) (*sseDocumentStream, error) {
	u, err := url.Parse(cl.baseURL() + apiPath("/v1/documents/%s/kv/events", docID))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("session", session)
	if afterRevision >= 0 {
		q.Set("after_revision", strconv.FormatInt(afterRevision, 10))
	}
	u.RawQuery = q.Encode()

	streamCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if cl.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cl.Token)
	}
	if cl.AgentName != "" {
		req.Header.Set("X-Slashdocs-Agent-Name", cl.AgentName)
	}
	httpClient, cleanup := cl.streamHTTPClient()
	resp, err := httpClient.Do(req)
	if err != nil {
		cleanup()
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		ct := resp.Header.Get("Content-Type")
		statusCode := resp.StatusCode
		_ = resp.Body.Close()
		cleanup()
		cancel()
		return nil, classifySSEErrorResponse(statusCode, ct)
	}

	s := &sseDocumentStream{
		cl:        cl,
		docID:     docID,
		versionID: versionID,
		session:   session,
		body:      resp.Body,
		events:    make(chan streamEvent, 64),
		cancel:    cancel,
		done:      make(chan struct{}),
		cleanup:   cleanup,
		status:    status,
		threadID:  threadID,
	}
	s.SetStatus(streamCtx, status, threadID)
	go s.readLoop(streamCtx)
	go s.heartbeatLoop(streamCtx)
	return s, nil
}

func (s *sseDocumentStream) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(ssePresenceHeartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-ticker.C:
			s.stateMu.Lock()
			closed := s.closed
			s.stateMu.Unlock()
			if closed {
				return
			}
			s.postPresence(ctx)
		}
	}
}

type sseFrameParser struct {
	dataLines []string
	eventName string
	eventID   int64
}

func (p *sseFrameParser) feedLine(line string) {
	if strings.HasPrefix(line, ":") {
		return
	}
	switch {
	case strings.HasPrefix(line, "event:"):
		p.eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
	case strings.HasPrefix(line, "id:"):
		if parsed, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "id:")), 10, 64); err == nil {
			p.eventID = parsed
		}
	case strings.HasPrefix(line, "data:"):
		p.dataLines = append(p.dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
	}
}

func (p *sseFrameParser) flush() (streamEvent, bool) {
	if len(p.dataLines) == 0 {
		p.eventName = ""
		p.eventID = 0
		return streamEvent{}, false
	}
	raw := strings.Join(p.dataLines, "\n")
	p.dataLines = nil
	eventName, eventID := p.eventName, p.eventID
	p.eventName = ""
	p.eventID = 0
	var ev streamEvent
	if json.Unmarshal([]byte(raw), &ev) != nil {
		return streamEvent{}, false
	}
	if ev.Kind == "" && eventName != "" {
		ev.Kind = eventName
	}
	if eventID > 0 {
		ev.Revision = eventID
	} else if ev.Kind == "presence" {
		ev.Revision = 0
	}
	return ev, true
}

func (s *sseDocumentStream) readLoop(ctx context.Context) {
	defer close(s.done)
	defer close(s.events)
	defer func() { _ = s.body.Close() }()

	// Liveness watchdog: server emits ": keepalive\n\n" every 25s; if nothing
	// arrives for 60s, abort the stalled socket so the caller reconnects.
	watchdog := time.AfterFunc(sseReadLivenessTimeout, func() {
		s.setErr(errors.New("sse stream timed out waiting for keepalive"))
		s.cancel()
		_ = s.body.Close()
	})
	defer watchdog.Stop()

	scanner := bufio.NewScanner(s.body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var parser sseFrameParser

	for scanner.Scan() {
		watchdog.Reset(sseReadLivenessTimeout)
		line := scanner.Text()
		if line != "" {
			parser.feedLine(line)
			continue
		}
		ev, ok := parser.flush()
		if !ok {
			continue
		}
		select {
		case s.events <- ev:
		case <-ctx.Done():
			return
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		s.setErr(err)
	}
}

func (s *sseDocumentStream) setErr(err error) {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.err == nil {
		s.err = err
	}
}

func (s *sseDocumentStream) Transport() string { return "sse" }

func (s *sseDocumentStream) Events() <-chan streamEvent { return s.events }

func (s *sseDocumentStream) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

func (s *sseDocumentStream) postPresence(ctx context.Context) {
	s.postMu.Lock()
	defer s.postMu.Unlock()
	s.stateMu.Lock()
	if s.closed {
		s.stateMu.Unlock()
		return
	}
	status, threadID := s.status, s.threadID
	s.stateMu.Unlock()
	body := map[string]any{
		"session":      s.session,
		"version":      s.versionID,
		"agent_status": status,
	}
	if status == "working" && threadID != "" {
		body["thread_id"] = threadID
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, _ = s.cl.doJSONContext(reqCtx, "POST", apiPath("/v1/documents/%s/presence", s.docID), body)
}

func (s *sseDocumentStream) SetStatus(ctx context.Context, status, threadID string) {
	s.stateMu.Lock()
	if s.closed {
		s.stateMu.Unlock()
		return
	}
	s.status = status
	if status == "working" {
		s.threadID = threadID
	} else {
		s.threadID = ""
	}
	s.stateMu.Unlock()
	s.postPresence(ctx)
}

func (s *sseDocumentStream) Close() {
	s.closeOnce.Do(func() {
		s.stateMu.Lock()
		s.closed = true
		s.stateMu.Unlock()
		s.cancel()
		_ = s.body.Close()
		<-s.done
		if s.cleanup != nil {
			s.cleanup()
		}
	})
}
