package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestWatchStreamsWebSocketPushAndIgnoresAgentComments(t *testing.T) {
	var (
		mu       sync.Mutex
		statuses []string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_ws", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_ws", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_ws/comments", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"items": []any{}})
	})
	mux.HandleFunc("GET /v1/documents/doc_ws/live", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

		// Read initial watching presence from CLI.
		go func() {
			for {
				var msg map[string]any
				if err := wsjson.Read(r.Context(), conn, &msg); err != nil {
					return
				}
				if s, _ := msg["agent_status"].(string); s != "" {
					mu.Lock()
					statuses = append(statuses, s)
					mu.Unlock()
				}
			}
		}()

		// First push an agent-authored comment: must be ignored to prevent loops.
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 10,
			"event": map[string]any{
				"document_id": "doc_ws",
				"revision":    10,
				"kind":        "comments",
				"updated_by":  map[string]any{"type": "user", "id": "usr_1", "name": "Anurag", "agent": true, "via": "cli"},
				"data": map[string]any{
					"id":         "cmt_agent",
					"action":     "created",
					"comment_id": "cmt_agent",
					"thread": map[string]any{
						"id":     "cmt_agent",
						"status": "open",
						"body":   "Self echo",
						"author": map[string]any{"type": "user", "id": "usr_1", "name": "Anurag", "agent": true, "via": "cli"},
					},
				},
			},
		})

		// Then push a human comment from the exact same user account.
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 11,
			"event": map[string]any{
				"document_id": "doc_ws",
				"revision":    11,
				"kind":        "comments",
				"updated_by":  map[string]any{"type": "user", "id": "usr_1", "name": "Anurag"},
				"data": map[string]any{
					"id":         "cmt_human",
					"action":     "created",
					"comment_id": "cmt_human",
					"thread": map[string]any{
						"id":            "cmt_human",
						"status":        "open",
						"body":          "Clarify section 2",
						"selected_text": "latency budget",
						"author":        map[string]any{"type": "user", "id": "usr_1", "name": "Anurag", "email": "anurag@example.com"},
					},
				},
			},
		})
		<-r.Context().Done()
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	got, err := Execute([]string{"docs", "watch", "doc_ws", "--once", "--settle", "0s", "--timeout", "5s", "--include-pending=false"})
	if err != nil {
		t.Fatalf("watch failed: %v", err)
	}
	var batch watchBatch
	if err := json.Unmarshal([]byte(strings.TrimSpace(got)), &batch); err != nil {
		t.Fatalf("invalid NDJSON output %q: %v", got, err)
	}
	if batch.Event != "comment" || batch.DocumentID != "doc_ws" || batch.Revision != 11 {
		t.Fatalf("unexpected batch header: %+v", batch)
	}
	if len(batch.Threads) != 1 || rawObjectID(batch.Threads[0]) != "cmt_human" {
		t.Fatalf("expected only cmt_human, got %d threads: %s", len(batch.Threads), got)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(statuses) == 0 || statuses[0] != "watching" {
		t.Fatalf("expected watching presence announcement, got %v", statuses)
	}
}

func TestWatchFallsBackToSSEAndRunsExecCallback(t *testing.T) {
	var (
		mu       sync.Mutex
		statuses []string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_sse", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_sse", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_sse/live", func(w http.ResponseWriter, r *http.Request) {
		// Simulate proxy rejecting WebSocket upgrade.
		http.Error(w, "upgrade unavailable", http.StatusBadRequest)
	})
	mux.HandleFunc("POST /v1/documents/doc_sse/presence", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if s, _ := body["agent_status"].(string); s != "" {
			mu.Lock()
			statuses = append(statuses, s)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/documents/doc_sse/kv/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		evJSON, _ := json.Marshal(map[string]any{
			"document_id": "doc_sse",
			"revision":    42,
			"kind":        "comments",
			"updated_by":  map[string]any{"type": "user", "id": "usr_2", "name": "Priya", "email": "priya@example.com"},
			"data": map[string]any{
				"id":         "cmt_sse",
				"action":     "created",
				"comment_id": "cmt_sse",
				"thread": map[string]any{
					"id":            "cmt_sse",
					"status":        "open",
					"body":          "Add rollback steps",
					"selected_text": "Deployment",
					"author":        map[string]any{"type": "user", "id": "usr_2", "name": "Priya", "email": "priya@example.com"},
				},
			},
		})
		_, _ = fmt.Fprintf(w, "id: 42\nevent: comments\ndata: %s\n\n", evJSON)
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	capturePath := filepath.Join(t.TempDir(), "captured.txt")
	execScript := fmt.Sprintf(`cat > %q.stdin && printf '%%s|%%s|%%s|%%s|%%s' "$SLASHDOCS_DOC_ID" "$SLASHDOCS_THREAD_ID" "$SLASHDOCS_COMMENT_BODY" "$SLASHDOCS_QUOTE" "$SLASHDOCS_AUTHOR_NAME" > %q`, capturePath, capturePath)

	_, err := Execute([]string{"docs", "watch", "doc_sse", "--once", "--settle", "0s", "--timeout", "5s", "--include-pending=false", "--exec", execScript})
	if err != nil {
		t.Fatalf("watch --exec failed: %v", err)
	}
	//nolint:gosec // G304: test capture path inside t.TempDir().
	envGot, err := os.ReadFile(capturePath)
	if err != nil {
		t.Fatalf("read capture file: %v", err)
	}
	wantEnv := "doc_sse|cmt_sse|Add rollback steps|Deployment|Priya"
	if string(envGot) != wantEnv {
		t.Fatalf("exec env = %q, want %q", string(envGot), wantEnv)
	}
	//nolint:gosec // G304: test capture path inside t.TempDir().
	stdinGot, err := os.ReadFile(capturePath + ".stdin")
	if err != nil {
		t.Fatalf("read stdin capture: %v", err)
	}
	if !strings.Contains(string(stdinGot), `"cmt_sse"`) {
		t.Fatalf("expected JSON payload on stdin, got %q", string(stdinGot))
	}

	mu.Lock()
	defer mu.Unlock()
	hasWorking := false
	for _, s := range statuses {
		if s == "working" {
			hasWorking = true
		}
	}
	if !hasWorking {
		t.Fatalf("expected working presence status during --exec, got %v", statuses)
	}
}

func TestWaitUsesWebSocketPushWithoutPolling(t *testing.T) {
	var (
		mu           sync.Mutex
		commentCalls int
		threadReady  bool
	)
	createdAt := time.Now().Add(20 * time.Millisecond)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_push", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_push", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_push/comments", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		commentCalls++
		ready := threadReady
		mu.Unlock()
		if !ready {
			writeTestJSON(t, w, map[string]any{"items": []any{}})
			return
		}
		writeTestJSON(t, w, map[string]any{
			"items": []any{
				map[string]any{
					"id":         "cmt_live",
					"status":     "open",
					"body":       "Fix typo",
					"author":     map[string]any{"type": "user", "id": "usr_1", "name": "alice"},
					"created_at": createdAt.Format(time.RFC3339Nano),
				},
			},
		})
	})
	mux.HandleFunc("GET /v1/documents/doc_push/approvals", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"items": []any{}})
	})
	mux.HandleFunc("GET /v1/documents/doc_push/live", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()
		time.Sleep(40 * time.Millisecond)
		mu.Lock()
		threadReady = true
		mu.Unlock()
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 5,
			"event": map[string]any{
				"document_id": "doc_push",
				"revision":    5,
				"kind":        "comments",
				"updated_by":  map[string]any{"type": "user", "id": "usr_1", "name": "alice"},
				"data": map[string]any{
					"id":         "cmt_live",
					"action":     "created",
					"comment_id": "cmt_live",
					"thread": map[string]any{
						"id":     "cmt_live",
						"status": "open",
						"body":   "Fix typo",
						"author": map[string]any{"type": "user", "id": "usr_1", "name": "alice"},
					},
				},
			},
		})
		<-r.Context().Done()
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Make waitPoll huge to prove wait did not poll.
	origPoll := waitPoll
	waitPoll = time.Hour
	t.Cleanup(func() { waitPoll = origPoll })

	start := time.Now()
	got, err := Execute([]string{"docs", "wait", "doc_push", "--settle", "0s", "--timeout", "5s"})
	if err != nil {
		t.Fatalf("wait failed: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("expected immediate push return, took %v", time.Since(start))
	}
	if !strings.Contains(got, "cmt_live") || !strings.Contains(got, "Fix typo") {
		t.Fatalf("unexpected wait output: %q", got)
	}
	mu.Lock()
	calls := commentCalls
	mu.Unlock()
	if calls > 3 {
		t.Fatalf("expected push-triggered reads only (<=3), got %d calls", calls)
	}
}

func TestPrincipalLabelMarksAgentUsers(t *testing.T) {
	human := map[string]any{"type": "user", "id": "usr_1", "name": "Anurag Rao"}
	if got := principalLabel(human); got != "Anurag Rao" {
		t.Fatalf("human label = %q, want Anurag Rao", got)
	}
	agentUser := map[string]any{"type": "user", "id": "usr_1", "name": "Anurag Rao", "agent": true, "via": "mcp"}
	if got := principalLabel(agentUser); got != "Anurag Rao [agent]" {
		t.Fatalf("agent user label = %q, want Anurag Rao [agent]", got)
	}
	sa := map[string]any{"type": "service_account", "id": "sa_1", "name": "Review Bot", "agent": true, "via": "service_account"}
	if got := principalLabel(sa); got != "Review Bot" {
		t.Fatalf("service account label = %q, want Review Bot", got)
	}
}

func TestWatchReconnectsAfterTransient503AndPreservesBatch(t *testing.T) {
	var (
		mu       sync.Mutex
		attempts int
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_reconn", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_reconn", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_reconn/live", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		attempt := attempts
		mu.Unlock()
		if attempt == 1 {
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 21,
			"event": map[string]any{
				"document_id": "doc_reconn",
				"revision":    21,
				"kind":        "comments",
				"updated_by":  map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
				"data": map[string]any{
					"id":         "cmt_after_reconn",
					"action":     "created",
					"comment_id": "cmt_after_reconn",
					"thread": map[string]any{
						"id":     "cmt_after_reconn",
						"status": "open",
						"body":   "Arrived after 503",
						"author": map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
					},
				},
			},
		})
		<-r.Context().Done()
	})
	mux.HandleFunc("GET /v1/documents/doc_reconn/kv/events", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	got, err := Execute([]string{"docs", "watch", "doc_reconn", "--once", "--settle", "0s", "--timeout", "5s", "--include-pending=false"})
	if err != nil {
		t.Fatalf("watch should reconnect after 503, got error: %v", err)
	}
	if !strings.Contains(got, `"cmt_after_reconn"`) {
		t.Fatalf("expected cmt_after_reconn after reconnect, got %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts < 2 {
		t.Fatalf("expected >= 2 WS attempts, got %d", attempts)
	}
}

func TestWatchMultiThreadBatchFileAndAgentNameHeader(t *testing.T) {
	var (
		mu             sync.Mutex
		gotAgentHeader string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_multi", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAgentHeader = r.Header.Get("X-Slashdocs-Agent-Name")
		mu.Unlock()
		writeTestJSON(t, w, map[string]any{"id": "doc_multi", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_multi/live", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()
		// Push two threads within the settle window, including a human reopen
		// on an agent-authored thread!
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 30,
			"event": map[string]any{
				"document_id": "doc_multi",
				"revision":    30,
				"kind":        "comments",
				"updated_by":  map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
				"data": map[string]any{
					"id":         "cmt_one",
					"action":     "created",
					"comment_id": "cmt_one",
					"thread": map[string]any{
						"id":     "cmt_one",
						"status": "open",
						"body":   "First note",
						"author": map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
					},
				},
			},
		})
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 31,
			"event": map[string]any{
				"document_id": "doc_multi",
				"revision":    31,
				"kind":        "comments",
				"updated_by":  map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
				"data": map[string]any{
					"id":         "cmt_reopened",
					"action":     "reopened",
					"comment_id": "cmt_reopened",
					"thread": map[string]any{
						"id":     "cmt_reopened",
						"status": "open",
						"body":   "Originally by agent",
						"author": map[string]any{"type": "user", "id": "usr_1", "name": "Alice", "agent": true, "via": "mcp"},
					},
				},
			},
		})
		<-r.Context().Done()
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	outFile := filepath.Join(t.TempDir(), "batch_meta.txt")
	execScript := fmt.Sprintf(`printf '%%s|%%s' "$SLASHDOCS_THREAD_COUNT" "$(wc -c < "$SLASHDOCS_BATCH_FILE" | tr -d ' ')" > %q`, outFile)
	_, err := Execute([]string{"--agent-name", "Claude Code", "docs", "watch", "doc_multi", "--once", "--settle", "80ms", "--timeout", "5s", "--include-pending=false", "--exec", execScript})
	if err != nil {
		t.Fatalf("watch failed: %v", err)
	}
	//nolint:gosec // G304: test capture path inside t.TempDir().
	meta, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read meta: %v", err)
	}
	parts := strings.Split(string(meta), "|")
	if len(parts) != 2 || parts[0] != "2" || parts[1] == "0" {
		t.Fatalf("expected 2 threads and non-empty SLASHDOCS_BATCH_FILE, got %q", string(meta))
	}
	mu.Lock()
	defer mu.Unlock()
	if gotAgentHeader != "Claude Code" {
		t.Fatalf("X-Slashdocs-Agent-Name = %q, want Claude Code", gotAgentHeader)
	}
}

func TestWatchRejects403WithExitCode3(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_secret", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"viewer role required"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	_, err := Execute([]string{"docs", "watch", "doc_secret", "--timeout", "2s"})
	if err == nil {
		t.Fatal("expected 403 error")
	}
	if code := ExitCode(err); code != 3 {
		t.Fatalf("ExitCode = %d, want 3 (err=%v)", code, err)
	}
}

func TestWatchTimeoutDuringReconnectBackoffDoesNotPanic(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_503", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_503", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_503/live", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	mux.HandleFunc("GET /v1/documents/doc_503/kv/events", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	_, err := Execute([]string{"docs", "watch", "doc_503", "--timeout", "150ms", "--include-pending=false"})
	if err != nil {
		t.Fatalf("watch timeout during reconnect backoff should exit cleanly, got: %v", err)
	}
}

func TestWatchDispatchesHumanEditReopenAndApprovalRevocation(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_edits", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_edits", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_edits/live", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

		push := func(rev int64, kind string, data map[string]any) {
			_ = wsjson.Write(r.Context(), conn, map[string]any{
				"id": rev,
				"event": map[string]any{
					"document_id": "doc_edits",
					"revision":    rev,
					"kind":        kind,
					"updated_by":  map[string]any{"type": "user", "id": "usr_1", "name": "Alice", "email": "alice@example.com"},
					"data":        data,
				},
			})
		}
		// 1. Created comment.
		push(1, "comments", map[string]any{
			"id": "cmt_1", "action": "created", "comment_id": "cmt_1",
			"thread": map[string]any{
				"id": "cmt_1", "status": "open", "body": "Initial text",
				"author": map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
			},
		})
		time.Sleep(40 * time.Millisecond)
		// 2. Human edits the exact same comment_id ("updated" must NOT be deduplicated!).
		push(2, "comments", map[string]any{
			"id": "cmt_1", "action": "updated", "comment_id": "cmt_1",
			"thread": map[string]any{
				"id": "cmt_1", "status": "open", "body": "Edited text",
				"author": map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
			},
		})
		time.Sleep(40 * time.Millisecond)
		// 3. Approval revocation must dispatch immediately with decision=revoked.
		push(3, "approvals", map[string]any{
			"action":      "revoked",
			"approval_id": "apv_9",
			"approver":    map[string]any{"type": "user", "id": "usr_1", "name": "Alice", "email": "alice@example.com"},
		})
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	got, err := Execute([]string{"docs", "watch", "doc_edits", "--settle", "0s", "--timeout", "350ms", "--include-pending=false"})
	if err != nil {
		t.Fatalf("watch failed: %v", err)
	}
	if !strings.Contains(got, "Initial text") || !strings.Contains(got, "Edited text") || !strings.Contains(got, `"revoked"`) {
		t.Fatalf("expected initial, edited, and revoked events in NDJSON output, got:\n%s", got)
	}
}

func TestWaitLocal501ApprovalsAndResolvedThreadNotResurrected(t *testing.T) {
	var (
		mu       sync.Mutex
		resolved bool
	)
	createdAt := time.Now().Add(10 * time.Millisecond)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_local501", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_local501", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_local501/approvals", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"code":"not_implemented","message":"approvals unavailable"}}`, http.StatusNotImplemented)
	})
	mux.HandleFunc("GET /v1/documents/doc_local501/comments", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		isResolved := resolved
		mu.Unlock()
		if isResolved {
			writeTestJSON(t, w, map[string]any{"items": []any{}})
			return
		}
		writeTestJSON(t, w, map[string]any{
			"items": []any{
				map[string]any{
					"id":         "cmt_temp",
					"status":     "open",
					"body":       "Nevermind",
					"author":     map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
					"created_at": createdAt.Format(time.RFC3339Nano),
				},
			},
		})
	})
	mux.HandleFunc("GET /v1/documents/doc_local501/live", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()
		// Push created then immediately resolved before settle expires.
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 1,
			"event": map[string]any{
				"document_id": "doc_local501", "revision": 1, "kind": "comments",
				"updated_by": map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
				"data": map[string]any{
					"id": "cmt_temp", "action": "created", "comment_id": "cmt_temp",
					"thread": map[string]any{
						"id": "cmt_temp", "status": "open", "body": "Nevermind",
						"author": map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
					},
				},
			},
		})
		time.Sleep(25 * time.Millisecond)
		mu.Lock()
		resolved = true
		mu.Unlock()
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 2,
			"event": map[string]any{
				"document_id": "doc_local501", "revision": 2, "kind": "comments",
				"updated_by": map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
				"data":       map[string]any{"id": "cmt_temp", "action": "resolved", "comment_id": "cmt_temp"},
			},
		})
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	got, err := Execute([]string{"docs", "wait", "doc_local501", "--settle", "120ms", "--timeout", "300ms"})
	if err != nil {
		t.Fatalf("wait failed on 501 approvals: %v", err)
	}
	if strings.Contains(got, "cmt_temp") {
		t.Fatalf("resolved thread should not be resurrected, got: %q", got)
	}
}

func TestWatchFromRevisionZeroAndSpecificApprovalDecisionRouting(t *testing.T) {
	var (
		mu          sync.Mutex
		gotAfterRev string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_apv", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_apv", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_apv/approvals", func(w http.ResponseWriter, r *http.Request) {
		// Pre-existing approval by Alice + brand-new rejection by Bob.
		writeTestJSON(t, w, map[string]any{
			"items": []any{
				map[string]any{
					"id":         "apv_alice",
					"decision":   "approved",
					"note":       "LGTM",
					"decided_at": "2026-12-22T10:00:00Z",
					"approver":   map[string]any{"type": "user", "id": "usr_alice", "name": "Alice", "email": "alice@example.com"},
				},
				map[string]any{
					"id":         "apv_bob",
					"decision":   "rejected",
					"note":       "Missing rollback plan",
					"decided_at": "2026-12-22T10:06:00Z",
					"approver":   map[string]any{"type": "user", "id": "usr_bob", "name": "Bob", "email": "bob@example.com"},
				},
			},
		})
	})
	mux.HandleFunc("GET /v1/documents/doc_apv/live", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAfterRev = r.URL.Query().Get("after_revision")
		mu.Unlock()
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 9,
			"event": map[string]any{
				"document_id": "doc_apv",
				"revision":    9,
				"kind":        "approvals",
				"updated_by":  map[string]any{"type": "user", "id": "usr_bob", "name": "Bob", "email": "bob@example.com"},
				"data": map[string]any{
					"action":      "rejected",
					"approval_id": "apv_bob",
					"decision":    "rejected",
					"note":        "Missing rollback plan",
					"approver":    map[string]any{"type": "user", "id": "usr_bob", "name": "Bob", "email": "bob@example.com"},
				},
			},
		})
		<-r.Context().Done()
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	outFile := filepath.Join(t.TempDir(), "decision.txt")
	execScript := fmt.Sprintf(`printf '%%s|%%s|%%s' "$SLASHDOCS_DECISION" "$SLASHDOCS_APPROVER_NAME" "$SLASHDOCS_DECISION_NOTE" > %q`, outFile)
	_, err := Execute([]string{"docs", "watch", "doc_apv", "--from-revision", "0", "--once", "--settle", "0s", "--timeout", "5s", "--exec", execScript})
	if err != nil {
		t.Fatalf("watch failed: %v", err)
	}
	mu.Lock()
	afterRev := gotAfterRev
	mu.Unlock()
	if afterRev != "0" {
		t.Fatalf("after_revision query param = %q, want \"0\"", afterRev)
	}
	//nolint:gosec // G304: test capture path inside t.TempDir().
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read decision capture: %v", err)
	}
	if string(got) != "rejected|Bob|Missing rollback plan" {
		t.Fatalf("exported approval env = %q, want Bob's rejection (not Alice's old approval)", string(got))
	}
}

func TestWatchLiveEdgeUnIDdPresenceSnapshotDoesNotPoisonReconnectCursor(t *testing.T) {
	var (
		mu              sync.Mutex
		dialCount       int
		secondAfterRevs []string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/documents/doc_snap", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"id": "doc_snap", "current_version_id": "ver_1"})
	})
	mux.HandleFunc("GET /v1/documents/doc_snap/approvals", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(t, w, map[string]any{"items": []any{}})
	})
	mux.HandleFunc("GET /v1/documents/doc_snap/live", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		dialCount++
		n := dialCount
		if n >= 2 {
			secondAfterRevs = append(secondAfterRevs, r.URL.Query().Get("after_revision"))
		}
		mu.Unlock()
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()
		if n == 1 {
			// Un-ID'd historical presence snapshot + revision:0 position frame, then drop!
			_ = wsjson.Write(r.Context(), conn, map[string]any{
				"event": map[string]any{
					"document_id": "doc_snap",
					"revision":    14,
					"kind":        "presence",
					"data":        map[string]any{"session": "viewer_1"},
				},
			})
			_ = wsjson.Write(r.Context(), conn, map[string]any{
				"event": map[string]any{
					"document_id": "doc_snap",
					"revision":    0,
					"kind":        "document",
				},
			})
			time.Sleep(20 * time.Millisecond)
			_ = conn.Close(websocket.StatusGoingAway, "deploy")
			return
		}
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": 25,
			"event": map[string]any{
				"document_id": "doc_snap",
				"revision":    25,
				"kind":        "comments",
				"updated_by":  map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
				"data": map[string]any{
					"id": "cmt_live2", "action": "created", "comment_id": "cmt_live2",
					"thread": map[string]any{
						"id": "cmt_live2", "status": "open", "body": "Fresh live comment",
						"author": map[string]any{"type": "user", "id": "usr_1", "name": "Alice"},
					},
				},
			},
		})
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SLASHDOCS_TOKEN", "tok")
	t.Setenv("SLASHDOCS_SERVER", srv.URL)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	got, err := Execute([]string{"docs", "watch", "doc_snap", "--once", "--settle", "0s", "--timeout", "4s", "--include-pending=false"})
	if err != nil {
		t.Fatalf("watch failed: %v", err)
	}
	if !strings.Contains(got, `"cmt_live2"`) {
		t.Fatalf("expected cmt_live2, got %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(secondAfterRevs) == 0 || secondAfterRevs[0] != "" {
		t.Fatalf("reconnect after_revision = %v, want empty (live edge preserved)", secondAfterRevs)
	}
}
