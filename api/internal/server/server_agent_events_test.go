package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/kvevents"
	"github.com/razorpay/slashdocs/api/internal/repo"
	"github.com/razorpay/slashdocs/api/internal/server"
	"github.com/razorpay/slashdocs/internal/render"
)

type agentCallbackTestEnv struct {
	*mcpOAuthTestEnv
	srv      *server.Server
	ts       *httptest.Server
	doc      repo.Document
	ver      repo.Version
	mcpToken string
	cliToken string
}

func newAgentCallbackTestEnv(t *testing.T) *agentCallbackTestEnv {
	t.Helper()
	store := newTestStore(t)
	for _, p := range []auth.Principal{fixtureOwner, fixtureUser} {
		if _, err := store.UpsertGoogleUser(context.Background(), p.ID, p.Email, p.Name, "sub-"+p.ID, ""); err != nil {
			t.Fatalf("seed user %s: %v", p.ID, err)
		}
	}
	broker, err := kvevents.New(context.Background(), kvevents.Config{Mode: kvevents.ModeNotify}, store, kvevents.NewPostgresListenerFactory(store.Pool().Config().ConnString(), store.Pool()))
	if err != nil {
		t.Fatalf("start kv events broker: %v", err)
	}
	t.Cleanup(broker.Close)

	stateStore := auth.NewPostgresStateStore(store.Pool())
	resource := mcpTestOrigin + "/mcp"
	cfg := server.Config{
		Environment:   "test",
		AppOrigin:     mcpTestOrigin,
		SessionSecret: oauthTestSigningMaterial,
		Deployment:    server.DeploymentPublic,
	}
	dbAuth := auth.DBAuthenticator{Resolver: store, SessionSecret: oauthTestSigningMaterial, SecureCookies: true}
	srv := server.New(cfg,
		server.WithRepository(store),
		server.WithAuthenticator(dbAuth),
		server.WithStateStore(stateStore),
		server.WithDocumentKVEvents(broker),
	)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.CloseStreams()
		ts.Close()
	})

	doc, ver, err := store.CreateDocument(context.Background(), fixtureUser.WithActor(auth.ViaMCP, ""), "Design Spec", "", render.HTML, []byte("<p>Latency budget is 200ms.</p>"))
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}

	rawCLI, cliHash, err := auth.NewBearerToken("slashdocs_cli_")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCLICredential(context.Background(), fixtureUser.ID, "agent-cli", cliHash); err != nil {
		t.Fatal(err)
	}

	sessionCookie := auth.SessionCookieName(true) + "=" + (auth.SessionCodec{Secret: []byte(oauthTestSigningMaterial)}).Sign(fixtureUser.ID)
	mcpToken := auth.NewMCPAccessToken(fixtureUser.ID, resource, oauthTestSigningMaterial, time.Hour)

	return &agentCallbackTestEnv{
		mcpOAuthTestEnv: &mcpOAuthTestEnv{
			h:          srv.Handler(),
			store:      store,
			stateStore: stateStore,
			resource:   resource,
			cookie:     sessionCookie,
		},
		srv:      srv,
		ts:       ts,
		doc:      doc,
		ver:      ver,
		mcpToken: mcpToken,
		cliToken: rawCLI,
	}
}

func readMCPSSEMessage(t *testing.T, reader *bufio.Reader) map[string]any {
	t.Helper()
	lines := readSSEBlock(t, reader)
	for _, line := range lines {
		if strings.HasPrefix(line, "data: ") {
			var msg map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &msg); err != nil {
				t.Fatalf("unmarshal MCP SSE data %q: %v", line, err)
			}
			return msg
		}
	}
	t.Fatalf("SSE block had no data line: %v", lines)
	return nil
}

func TestActorIdentitySeparationWebCLIMCP(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// 1. Human posts a comment via Web UI (session cookie).
	humanCommentResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Tighten latency budget to 100ms","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{
			"Cookie":       e.cookie,
			"Origin":       mcpTestOrigin,
			"Content-Type": "application/json",
		})
	assertStatus(t, humanCommentResp, http.StatusCreated)
	var humanComment struct {
		ID     string `json:"id"`
		Author struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Agent bool   `json:"agent"`
			Via   string `json:"via"`
		} `json:"author"`
	}
	if err := json.Unmarshal(humanCommentResp.Body.Bytes(), &humanComment); err != nil {
		t.Fatal(err)
	}
	if humanComment.Author.Agent || humanComment.Author.Via != "" {
		t.Fatalf("web comment author should be human, got %+v", humanComment.Author)
	}

	// 2. Agent replies via CLI bearer token (same user ID!).
	cliReplyResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments/"+humanComment.ID+"/replies",
		`{"body":"Updated latency budget to 100ms via CLI."}`,
		map[string]string{
			"Authorization": "Bearer " + e.cliToken,
			"Content-Type":  "application/json",
		})
	assertStatus(t, cliReplyResp, http.StatusCreated)
	var cliReply struct {
		ID     string `json:"id"`
		Author struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Agent bool   `json:"agent"`
			Via   string `json:"via"`
		} `json:"author"`
	}
	if err := json.Unmarshal(cliReplyResp.Body.Bytes(), &cliReply); err != nil {
		t.Fatal(err)
	}
	if !cliReply.Author.Agent || cliReply.Author.Via != "cli" {
		t.Fatalf("CLI reply should be agent via=cli, got %+v", cliReply.Author)
	}

	// 3. Agent replies via MCP OAuth token (same user ID!).
	mcpReplyRes := assertMCPToolOK(t, callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "reply_comment", map[string]any{
		"document_id": e.doc.ID,
		"comment_id":  humanComment.ID,
		"body":        "Also verified SLOs via MCP.",
	}), `"event_revision"`)
	mcpReply := mustMCPObject(t, mcpReplyRes)
	mcpAuthor, _ := mcpReply["author"].(map[string]any)
	if mcpAuthor["agent"] != true || mcpAuthor["via"] != "mcp" {
		t.Fatalf("MCP reply author = %#v, want agent=true via=mcp", mcpAuthor)
	}

	// 4. Human in Web UI sees thread as UNREAD and in INBOX because their agent replied!
	listResp := do(t, e.h, http.MethodGet, "/v1/documents/"+e.doc.ID+"/comments", "", map[string]string{"Cookie": e.cookie})
	assertStatus(t, listResp, http.StatusOK)
	var listed struct {
		Items []struct {
			ID      string `json:"id"`
			Unread  bool   `json:"unread"`
			Replies []struct {
				ID     string `json:"id"`
				Author struct {
					Agent bool   `json:"agent"`
					Via   string `json:"via"`
				} `json:"author"`
			} `json:"replies"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listResp.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || !listed.Items[0].Unread {
		t.Fatalf("expected human to see agent replies as unread, got %+v", listed.Items)
	}
	if len(listed.Items[0].Replies) != 2 || !listed.Items[0].Replies[0].Author.Agent || !listed.Items[0].Replies[1].Author.Agent {
		t.Fatalf("expected persisted agent flags on replies, got %+v", listed.Items[0].Replies)
	}

	inboxResp := do(t, e.h, http.MethodGet, "/v1/me/inbox", "", map[string]string{"Cookie": e.cookie})
	assertStatus(t, inboxResp, http.StatusOK)
	var inbox struct {
		Items []struct {
			Kind string `json:"kind"`
			From struct {
				Agent bool   `json:"agent"`
				Via   string `json:"via"`
			} `json:"from"`
		} `json:"items"`
	}
	if err := json.Unmarshal(inboxResp.Body.Bytes(), &inbox); err != nil {
		t.Fatal(err)
	}
	if len(inbox.Items) != 1 || !inbox.Items[0].From.Agent {
		t.Fatalf("expected agent reply in human inbox, got %+v", inbox.Items)
	}

	// 5. Independent reactions: agent reacts with "eyes", human does NOT see reacted=true, and can also react with "eyes".
	assertMCPToolOK(t, callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "react_comment", map[string]any{
		"document_id": e.doc.ID,
		"comment_id":  humanComment.ID,
		"emoji":       "eyes",
	}), "")
	afterAgentReact := do(t, e.h, http.MethodGet, "/v1/documents/"+e.doc.ID+"/comments", "", map[string]string{"Cookie": e.cookie})
	assertStatus(t, afterAgentReact, http.StatusOK)
	var reactView struct {
		Items []struct {
			Reactions []struct {
				Emoji    string `json:"emoji"`
				Count    int    `json:"count"`
				Reacted  bool   `json:"reacted"`
				Reactors []struct {
					Agent bool   `json:"agent"`
					Via   string `json:"via"`
				} `json:"reactors"`
			} `json:"reactions"`
		} `json:"items"`
	}
	if err := json.Unmarshal(afterAgentReact.Body.Bytes(), &reactView); err != nil {
		t.Fatal(err)
	}
	if len(reactView.Items[0].Reactions) != 1 || reactView.Items[0].Reactions[0].Reacted || !reactView.Items[0].Reactions[0].Reactors[0].Agent {
		t.Fatalf("human should not see agent reaction as own reacted=true: %+v", reactView.Items[0].Reactions)
	}

	// Human also reacts with "eyes" -> count becomes 2!
	assertStatus(t, do(t, e.h, http.MethodPut, "/v1/documents/"+e.doc.ID+"/comments/"+humanComment.ID+"/reactions/eyes", "", map[string]string{
		"Cookie": e.cookie, "Origin": mcpTestOrigin,
	}), http.StatusNoContent)
	afterBothReact := do(t, e.h, http.MethodGet, "/v1/documents/"+e.doc.ID+"/comments", "", map[string]string{"Cookie": e.cookie})
	if err := json.Unmarshal(afterBothReact.Body.Bytes(), &reactView); err != nil {
		t.Fatal(err)
	}
	if reactView.Items[0].Reactions[0].Count != 2 || !reactView.Items[0].Reactions[0].Reacted {
		t.Fatalf("expected human+agent independent reactions count=2 reacted=true, got %+v", reactView.Items[0].Reactions[0])
	}

	// 6. Version history preserves agent attribution.
	verResp := do(t, e.h, http.MethodGet, "/v1/documents/"+e.doc.ID+"/versions", "", map[string]string{"Cookie": e.cookie})
	assertStatus(t, verResp, http.StatusOK)
	var versions struct {
		Items []struct {
			CreatedBy struct {
				Agent bool   `json:"agent"`
				Via   string `json:"via"`
			} `json:"created_by"`
		} `json:"items"`
	}
	if err := json.Unmarshal(verResp.Body.Bytes(), &versions); err != nil {
		t.Fatal(err)
	}
	if len(versions.Items) != 1 || !versions.Items[0].CreatedBy.Agent || versions.Items[0].CreatedBy.Via != "mcp" {
		t.Fatalf("expected initial version created by agent via mcp, got %+v", versions.Items)
	}
}

func TestMCPEventsExtensionStreamAndLoopPrevention(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// 1. server/discover advertises io.modelcontextprotocol/events and resource subscriptions.
	disc := statelessMCPRequest(t, e.mcpOAuthTestEnv, e.mcpToken, string(mcp.MethodServerDiscover), mcp.ProtocolVersion20260728)
	assertStatus(t, disc, http.StatusOK)
	if !strings.Contains(disc.Body.String(), "io.modelcontextprotocol/events") {
		t.Fatalf("server/discover missing events extension: %s", disc.Body.String())
	}

	// 2. events/list returns the event catalog.
	listReq := mcpPost(t, e.mcpOAuthTestEnv, e.mcpToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "events/list", "params": map[string]any{},
	})
	assertStatus(t, listReq, http.StatusOK)
	if !strings.Contains(listReq.Body.String(), "document.comment.created") || !strings.Contains(listReq.Body.String(), "document.feedback") {
		t.Fatalf("events/list missing events: %s", listReq.Body.String())
	}

	// 3. Open an events/stream SSE connection (push, zero polling).
	streamCtx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	body := marshalMCP(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "events/stream",
		"params": map[string]any{
			"_meta": map[string]any{
				mcp.MetaKeyProtocolVersion: mcp.ProtocolVersion20260728,
			},
			"name":      "document.comment.created",
			"arguments": map[string]any{"document_id": e.doc.ID},
		},
	})
	req, err := http.NewRequestWithContext(streamCtx, http.MethodPost, e.ts.URL+"/mcp", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.mcpToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", mcp.ProtocolVersion20260728)
	req.Header.Set("Mcp-Method", "events/stream")
	resp, err := e.ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("events/stream status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	reader := bufio.NewReader(resp.Body)

	// First SSE event is notifications/events/active.
	active := readMCPSSEMessage(t, reader)
	if active["method"] != "notifications/events/active" {
		t.Fatalf("first event = %#v, want notifications/events/active", active)
	}

	// Human posts a comment in the web UI -> pushed immediately!
	started := time.Now()
	createResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Please add a rollout section","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, createResp, http.StatusCreated)
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(createResp.Body.Bytes(), &created)

	evMsg := readMCPSSEMessage(t, reader)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("push callback took %v, expected near-instant push", elapsed)
	}
	if evMsg["method"] != "notifications/events/event" {
		t.Fatalf("got method %v, want notifications/events/event", evMsg["method"])
	}
	params, _ := evMsg["params"].(map[string]any)
	data, _ := params["data"].(map[string]any)
	if data["thread_id"] != created.ID || data["body"] != "Please add a rollout section" || data["action"] != "created" {
		t.Fatalf("unexpected event payload: %#v", data)
	}
	cursorAfterFirst, _ := params["cursor"].(string)

	// Agent replies via MCP -> MUST NOT trigger a callback loop!
	assertMCPToolOK(t, callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "reply_comment", map[string]any{
		"document_id": e.doc.ID,
		"comment_id":  created.ID,
		"body":        "Added the rollout section.",
	}), "")

	// Human reacts with +1 -> MUST NOT trigger a comment callback!
	assertStatus(t, do(t, e.h, http.MethodPut, "/v1/documents/"+e.doc.ID+"/comments/"+created.ID+"/reactions/+1", "", map[string]string{
		"Cookie": e.cookie, "Origin": mcpTestOrigin,
	}), http.StatusNoContent)

	// Human posts a follow-up reply -> SHOULD be the very next pushed event!
	assertStatus(t, do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments/"+created.ID+"/replies",
		`{"body":"Also mention rollback criteria"}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"}), http.StatusCreated)

	nextMsg := readMCPSSEMessage(t, reader)
	nextParams, _ := nextMsg["params"].(map[string]any)
	nextData, _ := nextParams["data"].(map[string]any)
	if nextData["action"] != "replied" || nextData["body"] != "Also mention rollback criteria" {
		t.Fatalf("expected human reply (skipping agent reply and reaction), got %#v", nextData)
	}

	// 4. events/poll from cursorAfterFirst returns only the human follow-up reply.
	pollResp := mcpPost(t, e.mcpOAuthTestEnv, e.mcpToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 99, "method": "events/poll",
		"params": map[string]any{
			"name":      "document.comment.created",
			"arguments": map[string]any{"document_id": e.doc.ID},
			"cursor":    cursorAfterFirst,
		},
	})
	assertStatus(t, pollResp, http.StatusOK)
	var polled struct {
		Result struct {
			Events []struct {
				Data struct {
					Body string `json:"body"`
				} `json:"data"`
			} `json:"events"`
		} `json:"result"`
	}
	decodeMCPResponse(t, pollResp, &polled)
	if len(polled.Result.Events) != 1 || polled.Result.Events[0].Data.Body != "Also mention rollback criteria" {
		t.Fatalf("events/poll got %+v, want single human reply", polled.Result.Events)
	}

	// 5. Unauthorized user cannot stream or poll events for a private doc.
	otherToken := auth.NewMCPAccessToken(fixtureOwner.ID, e.resource, oauthTestSigningMaterial, time.Hour)
	denied := mcpPost(t, e.mcpOAuthTestEnv, otherToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 100, "method": "events/stream",
		"params": map[string]any{
			"name":      "document.comment.created",
			"arguments": map[string]any{"document_id": e.doc.ID},
		},
	})
	if !strings.Contains(denied.Body.String(), "viewer role required") {
		t.Fatalf("expected fail-closed viewer role error, got %s", denied.Body.String())
	}
}

func TestMCPSubscriptionsListenAndWatchCommentsTool(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// 1. 2026-07-28 subscriptions/listen on slashdocs://documents/{id}/comments pushes notifications/resources/updated.
	subCtx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	subBody := marshalMCP(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      7,
		"method":  "subscriptions/listen",
		"params": map[string]any{
			"_meta": map[string]any{
				mcp.MetaKeyProtocolVersion:    mcp.ProtocolVersion20260728,
				mcp.MetaKeyClientCapabilities: map[string]any{},
			},
			"notifications": map[string]any{
				"resourceSubscriptions": []string{"slashdocs://documents/" + e.doc.ID + "/comments"},
			},
		},
	})
	req, err := http.NewRequestWithContext(subCtx, http.MethodPost, e.ts.URL+"/mcp", bytes.NewReader([]byte(subBody)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.mcpToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", mcp.ProtocolVersion20260728)
	req.Header.Set("Mcp-Method", "subscriptions/listen")
	resp, err := e.ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	reader := bufio.NewReader(resp.Body)

	ack := readMCPSSEMessage(t, reader)
	if ack["method"] != mcp.MethodNotificationSubscriptionsAcknowledged {
		t.Fatalf("first message = %#v, want acknowledged", ack)
	}

	// Human comments -> resource update notification pushed immediately!
	assertStatus(t, do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Check error budget","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"}), http.StatusCreated)

	updated := readMCPSSEMessage(t, reader)
	if updated["method"] != mcp.MethodNotificationResourceUpdated {
		t.Fatalf("got %#v, want notifications/resources/updated", updated)
	}
	cancel()

	// 2. watch_comments tool returns pending unaddressed human comments immediately when after_revision is omitted.
	watchRes := mustMCPObject(t, assertMCPToolOK(t, callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "watch_comments", map[string]any{
		"document_id":     e.doc.ID,
		"settle_seconds":  0,
		"timeout_seconds": 5,
	}), `"feedback"`))
	threads, _ := watchRes["threads"].([]any)
	if len(threads) != 1 {
		t.Fatalf("expected 1 pending human thread, got %#v", watchRes)
	}
	cursor, _ := watchRes["cursor"].(string)

	// 3. watch_comments with after_revision waits cleanly for the NEXT human comment (push-driven!).
	type toolOut struct {
		obj map[string]any
	}
	done := make(chan toolOut, 1)
	go func() {
		rr := callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "watch_comments", map[string]any{
			"document_id":     e.doc.ID,
			"after_revision":  cursor,
			"settle_seconds":  0,
			"timeout_seconds": 5,
		})
		done <- toolOut{obj: mustMCPObject(t, assertMCPToolOK(t, rr, `"feedback"`))}
	}()

	time.Sleep(150 * time.Millisecond)
	assertStatus(t, do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Second round feedback","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"}), http.StatusCreated)

	select {
	case got := <-done:
		gotThreads, _ := got.obj["threads"].([]any)
		if len(gotThreads) != 1 {
			t.Fatalf("expected 1 new pushed thread, got %#v", got.obj)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for watch_comments push callback")
	}
}

func TestCommentReadsAndAuthorPermissionsSeparatedByActor(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// Human posts a comment via Web UI.
	createResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Human root comment","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, createResp, http.StatusCreated)
	var humanCmt struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(createResp.Body.Bytes(), &humanCmt)

	// Human marks the thread read via Web UI.
	assertStatus(t, do(t, e.h, http.MethodPut, "/v1/documents/"+e.doc.ID+"/comments/"+humanCmt.ID+"/read", "",
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin}), http.StatusNoContent)

	// Agent (CLI) MUST still see the human's comment as unread (SAME user ID!).
	agentUnread, err := e.store.UnreadCommentThreads(t.Context(), e.doc.ID, fixtureUser.WithActor(auth.ViaCLI, ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(agentUnread) != 1 || agentUnread[0] != humanCmt.ID {
		t.Fatalf("agent should still see human comment unread after human read it: %v", agentUnread)
	}

	// Agent (CLI) MUST NOT be allowed to delete the human's comment!
	delByAgent := do(t, e.h, http.MethodDelete, "/v1/documents/"+e.doc.ID+"/comments/"+humanCmt.ID, "",
		map[string]string{"Authorization": "Bearer " + e.cliToken})
	assertStatus(t, delByAgent, http.StatusForbidden)

	// Agent posts a reply with X-Slashdocs-Agent-Name header -> human sees agent_name & CAN delete it!
	replyByAgent := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments/"+humanCmt.ID+"/replies",
		`{"body":"Fixed in v2."}`,
		map[string]string{
			"Authorization":      "Bearer " + e.cliToken,
			"Content-Type":       "application/json",
			auth.AgentNameHeader: "\u202eClaude\u200b  Code\x00",
		})
	assertStatus(t, replyByAgent, http.StatusCreated)
	var agentReply struct {
		ID     string `json:"id"`
		Author struct {
			Agent     bool   `json:"agent"`
			Via       string `json:"via"`
			AgentName string `json:"agent_name"`
		} `json:"author"`
	}
	_ = json.Unmarshal(replyByAgent.Body.Bytes(), &agentReply)
	if !agentReply.Author.Agent || agentReply.Author.Via != "cli" || agentReply.Author.AgentName != "Claude Code" {
		t.Fatalf("unexpected agent reply author: %+v", agentReply.Author)
	}

	// Agent marks thread read -> human MUST STILL see agent's reply as unread (SAME user ID!).
	assertStatus(t, do(t, e.h, http.MethodPut, "/v1/documents/"+e.doc.ID+"/comments/"+humanCmt.ID+"/read", "",
		map[string]string{"Authorization": "Bearer " + e.cliToken}), http.StatusNoContent)
	humanUnread, err := e.store.UnreadCommentThreads(t.Context(), e.doc.ID, fixtureUser)
	if err != nil {
		t.Fatal(err)
	}
	if len(humanUnread) != 1 || humanUnread[0] != humanCmt.ID {
		t.Fatalf("human should still see agent reply unread after agent marked read: %v", humanUnread)
	}

	// Human CAN delete their own agent's reply.
	delByHuman := do(t, e.h, http.MethodDelete, "/v1/documents/"+e.doc.ID+"/comments/"+agentReply.ID, "",
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin})
	assertStatus(t, delByHuman, http.StatusNoContent)
}

func TestMCPEventsPollSkipsPresenceNoiseAndSetAgentStatusGuardsSession(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// Establish initial cursor via events/poll.
	initPoll := mcpPost(t, e.mcpOAuthTestEnv, e.mcpToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "events/poll",
		"params": map[string]any{
			"name":      "document.comment.created",
			"arguments": map[string]any{"document_id": e.doc.ID},
		},
	})
	assertStatus(t, initPoll, http.StatusOK)
	var initRes struct {
		Result struct {
			Cursor string `json:"cursor"`
		} `json:"result"`
	}
	_ = json.Unmarshal(initPoll.Body.Bytes(), &initRes)

	// Flood 12 presence events ahead of 1 human comment.
	for i := 0; i < 12; i++ {
		_ = e.store.AppendDocumentEvent(t.Context(), e.doc.ID, repo.DocumentEventPresence, json.RawMessage(`{"session":"viewer_noise_01"}`), fixtureOwner)
	}
	createResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Comment past presence noise","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, createResp, http.StatusCreated)

	// Poll with limit=5: must paginate internally past the 12 presence rows and return the comment!
	pollResp := mcpPost(t, e.mcpOAuthTestEnv, e.mcpToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "events/poll",
		"params": map[string]any{
			"name":      "document.comment.created",
			"arguments": map[string]any{"document_id": e.doc.ID},
			"cursor":    initRes.Result.Cursor,
			"limit":     5,
		},
	})
	assertStatus(t, pollResp, http.StatusOK)
	if !strings.Contains(pollResp.Body.String(), "Comment past presence noise") {
		t.Fatalf("events/poll was starved by presence noise: %s", pollResp.Body.String())
	}

	// set_agent_status must reject spoofed/unowned session IDs and thread_id with watching.
	spoofResp := mcpPost(t, e.mcpOAuthTestEnv, e.mcpToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{
			"name": "set_agent_status",
			"arguments": map[string]any{
				"document_id": e.doc.ID,
				"status":      "idle",
				"session":     "agent_deadbeef_0123456789abcdef",
			},
		},
	})
	assertStatus(t, spoofResp, http.StatusOK)
	if !strings.Contains(spoofResp.Body.String(), "unowned session") {
		t.Fatalf("expected unowned session rejection, got: %s", spoofResp.Body.String())
	}

	badThreadResp := mcpPost(t, e.mcpOAuthTestEnv, e.mcpToken, "", map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{
			"name": "set_agent_status",
			"arguments": map[string]any{
				"document_id": e.doc.ID,
				"status":      "watching",
				"thread_id":   "cmt_123",
			},
		},
	})
	assertStatus(t, badThreadResp, http.StatusOK)
	if !strings.Contains(badThreadResp.Body.String(), `only valid with status=\"working\"`) {
		t.Fatalf("expected thread_id validation error, got: %s", badThreadResp.Body.String())
	}
}

func TestActorWithActorDowngradeAndSanitizeAgentName(t *testing.T) {
	p := auth.Principal{Type: auth.PrincipalUser, ID: "usr_1"}.WithActor(auth.ViaMCP, "Claude Code")
	if !p.IsAgent() || p.AgentName != "Claude Code" {
		t.Fatalf("expected MCP agent, got %+v", p)
	}
	web := p.WithActor(auth.ViaWeb, "")
	if web.IsAgent() || web.Agent || web.Via != auth.ViaWeb || web.AgentName != "" {
		t.Fatalf("WithActor(ViaWeb) must clear Agent flag: %+v", web)
	}
	if got := auth.SanitizeAgentName("\x00  \u202e\u200b  \x00"); got != "" {
		t.Fatalf("whitespace/BiDi-only name = %q, want empty", got)
	}
}

func TestAgentCannotEditHumanCommentBodyEvenAsDocumentOwner(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// Human (who is also the document owner) posts a comment via Web UI.
	createResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Original human comment","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, createResp, http.StatusCreated)
	var humanCmt struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(createResp.Body.Bytes(), &humanCmt)

	// Owner's CLI agent MUST NOT be allowed to edit the human's comment body.
	editByAgent := do(t, e.h, http.MethodPatch, "/v1/documents/"+e.doc.ID+"/comments/"+humanCmt.ID,
		`{"body":"Hijacked by agent"}`,
		map[string]string{"Authorization": "Bearer " + e.cliToken, "Content-Type": "application/json"})
	assertStatus(t, editByAgent, http.StatusForbidden)

	// Owner's CLI agent CAN still resolve the thread.
	resolveByAgent := do(t, e.h, http.MethodPatch, "/v1/documents/"+e.doc.ID+"/comments/"+humanCmt.ID,
		`{"status":"resolved"}`,
		map[string]string{"Authorization": "Bearer " + e.cliToken, "Content-Type": "application/json"})
	assertStatus(t, resolveByAgent, http.StatusOK)
}

func TestMCPSubscriptionsListenUnicodeAndPaddingAndHeaderMismatch(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// 1. Unicode-escaped method name "subscriptions\u002flisten" must be intercepted
	// by our handler (not fall through to mcp-go) and per 2026-07-28 acknowledge
	// an empty intersection cleanly over SSE instead of returning method-not-found.
	unicodeBody := `{"jsonrpc":"2.0","id":1,"method":"subscriptions\u002flisten","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"},"notifications":{"resourceSubscriptions":[]}}}`
	rr := do(t, e.h, http.MethodPost, "/mcp", unicodeBody, map[string]string{
		"Authorization":        "Bearer " + e.mcpToken,
		"Content-Type":         "application/json",
		"Accept":               "application/json, text/event-stream",
		"Mcp-Protocol-Version": mcp.ProtocolVersion20260728,
		"Mcp-Method":           "subscriptions/listen",
	})
	assertStatus(t, rr, http.StatusOK)
	if !strings.Contains(rr.Body.String(), mcp.MethodNotificationSubscriptionsAcknowledged) {
		t.Fatalf("unicode-escaped subscriptions/listen was not intercepted cleanly: %s", rr.Body.String())
	}

	// 2. Leading whitespace > 64 KiB before "method":"subscriptions/listen" must also be intercepted.
	paddedBody := "{" + strings.Repeat(" ", 70*1024) + `"jsonrpc":"2.0","id":2,"method":"subscriptions/listen","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"},"notifications":{"resourceSubscriptions":[]}}}`
	rrPad := do(t, e.h, http.MethodPost, "/mcp", paddedBody, map[string]string{
		"Authorization":        "Bearer " + e.mcpToken,
		"Content-Type":         "application/json",
		"Accept":               "application/json, text/event-stream",
		"Mcp-Protocol-Version": mcp.ProtocolVersion20260728,
		"Mcp-Method":           "subscriptions/listen",
	})
	assertStatus(t, rrPad, http.StatusBadRequest)
	if !strings.Contains(rrPad.Body.String(), "64 KiB") {
		t.Fatalf("padded subscriptions/listen was not rejected with 64 KiB guard: %s", rrPad.Body.String())
	}

	// 3. Mismatched Mcp-Protocol-Version header vs _meta returns JSON-RPC -32020 (HEADER_MISMATCH).
	mismatchBody := marshalMCP(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "events/list",
		"params": map[string]any{
			"_meta": map[string]any{
				mcp.MetaKeyProtocolVersion: "2025-06-18",
			},
		},
	})
	rrMismatch := do(t, e.h, http.MethodPost, "/mcp", mismatchBody, map[string]string{
		"Authorization":        "Bearer " + e.mcpToken,
		"Content-Type":         "application/json",
		"Accept":               "application/json, text/event-stream",
		"Mcp-Protocol-Version": mcp.ProtocolVersion20260728,
		"Mcp-Method":           "events/list",
	})
	assertStatus(t, rrMismatch, http.StatusBadRequest)
	if !strings.Contains(rrMismatch.Body.String(), "-32020") {
		t.Fatalf("expected HEADER_MISMATCH (-32020), got: %s", rrMismatch.Body.String())
	}

	// 4. Legacy protocol calling subscriptions/listen receives -32601 METHOD_NOT_FOUND.
	legacySub := marshalMCP(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "subscriptions/listen",
		"params":  map[string]any{"notifications": map[string]any{}},
	})
	rrLegacy := do(t, e.h, http.MethodPost, "/mcp", legacySub, map[string]string{
		"Authorization":        "Bearer " + e.mcpToken,
		"Content-Type":         "application/json",
		"Accept":               "application/json, text/event-stream",
		"Mcp-Protocol-Version": "2025-06-18",
	})
	if !strings.Contains(rrLegacy.Body.String(), "-32601") {
		t.Fatalf("expected METHOD_NOT_FOUND (-32601) for legacy subscriptions/listen, got: %s", rrLegacy.Body.String())
	}
}

func TestApprovalAgentAttributionAndHumanApprovalProtection(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// Assign fixtureUser as approver.
	assertStatus(t, do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/approvers",
		`{"principal":{"type":"user","id":"`+fixtureUser.ID+`"}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"}), http.StatusCreated)

	// 1. CLI agent approves -> GET /approvals MUST preserve agent=true, via="cli", agent_name="Claude Code".
	cliApv := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/approvals",
		`{"version_id":"`+e.ver.ID+`","decision":"approved","note":"Agent verified"}`,
		map[string]string{
			"Authorization":      "Bearer " + e.cliToken,
			"Content-Type":       "application/json",
			auth.AgentNameHeader: "Claude Code",
		})
	assertStatus(t, cliApv, http.StatusCreated)
	listResp := do(t, e.h, http.MethodGet, "/v1/documents/"+e.doc.ID+"/approvals", "", map[string]string{"Cookie": e.cookie})
	assertStatus(t, listResp, http.StatusOK)
	var listed struct {
		Items []struct {
			ID       string `json:"id"`
			Approver struct {
				Agent     bool   `json:"agent"`
				Via       string `json:"via"`
				AgentName string `json:"agent_name"`
			} `json:"approver"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listResp.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || !listed.Items[0].Approver.Agent || listed.Items[0].Approver.Via != "cli" || listed.Items[0].Approver.AgentName != "Claude Code" {
		t.Fatalf("GET /approvals stripped agent attribution: %+v", listed.Items)
	}

	// 2. Human overwrites with web UI approval -> CLI agent MUST NOT overwrite or revoke it!
	humanApv := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/approvals",
		`{"version_id":"`+e.ver.ID+`","decision":"approved","note":"Human sign-off"}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, humanApv, http.StatusOK)

	cliOverwrite := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/approvals",
		`{"version_id":"`+e.ver.ID+`","decision":"rejected","note":"Agent hijack"}`,
		map[string]string{"Authorization": "Bearer " + e.cliToken, "Content-Type": "application/json"})
	assertStatus(t, cliOverwrite, http.StatusForbidden)

	cliRevoke := do(t, e.h, http.MethodDelete, "/v1/documents/"+e.doc.ID+"/approvals/"+listed.Items[0].ID, "",
		map[string]string{"Authorization": "Bearer " + e.cliToken})
	assertStatus(t, cliRevoke, http.StatusForbidden)
}

func TestWatchCommentsWakesOnApprovalRevocation(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// Assign fixtureUser as approver and record an approval via Web UI.
	reqResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/approvers",
		`{"principal":{"type":"user","id":"`+fixtureUser.ID+`"}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, reqResp, http.StatusCreated)

	apvResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/approvals",
		`{"version_id":"`+e.ver.ID+`","decision":"approved","note":"Looks good"}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, apvResp, http.StatusCreated)
	var apv struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(apvResp.Body.Bytes(), &apv)

	// Capture cursor at current revision via get_document.
	docObj := mustMCPObject(t, assertMCPToolOK(t, callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "get_document", map[string]any{
		"document_id": e.doc.ID,
	}), `"cursor"`))
	cursor, _ := docObj["cursor"].(string)

	done := make(chan map[string]any, 1)
	go func() {
		rr := callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "watch_comments", map[string]any{
			"document_id":       e.doc.ID,
			"after_revision":    cursor,
			"include_approvals": true,
			"settle_seconds":    0,
			"timeout_seconds":   5,
		})
		done <- mustMCPObject(t, assertMCPToolOK(t, rr, `"approval_event"`))
	}()

	time.Sleep(150 * time.Millisecond)
	delResp := do(t, e.h, http.MethodDelete, "/v1/documents/"+e.doc.ID+"/approvals/"+apv.ID, "",
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin})
	assertStatus(t, delResp, http.StatusNoContent)

	select {
	case got := <-done:
		ae, _ := got["approval_event"].(map[string]any)
		if ae["action"] != "revoked" || ae["approval_id"] != apv.ID {
			t.Fatalf("expected revoked approval_event, got %#v", got)
		}
		approver, _ := ae["approver"].(map[string]any)
		if approver["id"] != fixtureUser.ID {
			t.Fatalf("expected approver on revocation event, got %#v", ae)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for watch_comments to wake on approval revocation")
	}
}

func TestMCPOversizedDuplicateMethodKeyRejected(t *testing.T) {
	e := newAgentCallbackTestEnv(t)
	pad := strings.Repeat("x", (64<<10)+4096)

	cases := []struct {
		name string
		body string
	}{
		{
			name: "duplicate method key with subscriptions/listen last",
			body: fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","pad":%q,"method":"subscriptions/listen","params":{"notifications":{"resourceSubscriptions":["slashdocs://documents/%s/comments"]}}}`, pad, e.doc.ID),
		},
		{
			name: "duplicate method key with unicode escape last",
			body: fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","pad":%q,"method":"subscriptions\u002flisten","params":{"notifications":{"resourceSubscriptions":["slashdocs://documents/%s/comments"]}}}`, pad, e.doc.ID),
		},
		{
			name: "case-folded METHOD key after tools/call",
			body: fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"tools/call","pad":%q,"METHOD":"events/stream","params":{"name":"document.comment.created","arguments":{"document_id":%q}}}`, pad, e.doc.ID),
		},
		{
			name: "out-of-range number literal before subscriptions/listen",
			body: fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"overflow":1e400,"pad":%q,"method":"subscriptions/listen","params":{"notifications":{"resourceSubscriptions":["slashdocs://documents/%s/comments"]}}}`, pad, e.doc.ID),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := do(t, e.h, http.MethodPost, "/mcp", tc.body, map[string]string{
				"Authorization":        "Bearer " + e.mcpToken,
				"Content-Type":         "application/json",
				"Accept":               "application/json, text/event-stream",
				"Mcp-Protocol-Version": mcp.LATEST_PROTOCOL_VERSION,
				"Mcp-Method":           "tools/call",
			})
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("expected HTTP 400 INVALID_REQUEST, got %d: %s", rr.Code, rr.Body.String())
			}
			if !strings.Contains(rr.Body.String(), "-32600") {
				t.Fatalf("expected JSON-RPC INVALID_REQUEST (-32600), got: %s", rr.Body.String())
			}
		})
	}
}

func TestWatchCommentsClampsFutureCursor(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	done := make(chan map[string]any, 1)
	go func() {
		rr := callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "watch_comments", map[string]any{
			"document_id":     e.doc.ID,
			"cursor":          "rev:999999",
			"settle_seconds":  0,
			"timeout_seconds": 5,
		})
		done <- mustMCPObject(t, assertMCPToolOK(t, rr, `"status"`))
	}()

	time.Sleep(150 * time.Millisecond)
	createResp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Please clarify section 2","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, createResp, http.StatusCreated)

	select {
	case got := <-done:
		if got["status"] != "feedback" {
			t.Fatalf("expected status=feedback after clamping future cursor, got %#v", got)
		}
		if truncated, _ := got["truncated"].(bool); !truncated {
			t.Fatalf("expected truncated=true when cursor exceeded current revision, got %#v", got)
		}
		threads, _ := got["threads"].([]any)
		if len(threads) != 1 {
			t.Fatalf("expected 1 human thread after clamp, got %#v", got["threads"])
		}
		if cursor, _ := got["cursor"].(string); cursor == "rev:999999" {
			t.Fatalf("expected clamped cursor < rev:999999, got %q", cursor)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for watch_comments to recover from future cursor")
	}
}

func TestWatchCommentsPrunesResolvedAndDeletedDuringSettle(t *testing.T) {
	e := newAgentCallbackTestEnv(t)

	// Capture live edge cursor before starting watch.
	docObj := mustMCPObject(t, assertMCPToolOK(t, callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "get_document", map[string]any{
		"document_id": e.doc.ID,
	}), `"cursor"`))
	cursor, _ := docObj["cursor"].(string)

	done := make(chan map[string]any, 1)
	started := time.Now()
	go func() {
		rr := callMCPToolHTTP(t, e.mcpOAuthTestEnv, e.mcpToken, "watch_comments", map[string]any{
			"document_id":     e.doc.ID,
			"cursor":          cursor,
			"settle_seconds":  0.3,
			"timeout_seconds": 6,
		})
		done <- mustMCPObject(t, assertMCPToolOK(t, rr, `"status"`))
	}()

	time.Sleep(120 * time.Millisecond)

	// 1. Human posts a comment and resolves it before settle_seconds elapses.
	c1Resp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Never mind, resolving this","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, c1Resp, http.StatusCreated)
	var c1 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(c1Resp.Body.Bytes(), &c1)

	resResp := do(t, e.h, http.MethodPatch, "/v1/documents/"+e.doc.ID+"/comments/"+c1.ID,
		`{"status":"resolved"}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, resResp, http.StatusOK)

	// 2. Human posts a second comment and deletes it before settle_seconds elapses.
	c2Resp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Accidental comment","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, c2Resp, http.StatusCreated)
	var c2 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(c2Resp.Body.Bytes(), &c2)

	delResp := do(t, e.h, http.MethodDelete, "/v1/documents/"+e.doc.ID+"/comments/"+c2.ID, "",
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin})
	assertStatus(t, delResp, http.StatusNoContent)

	// Wait past the original settle window to prove withdrawn comments do not
	// fire early, then post a 3rd comment and verify resetSettleFor re-arms
	// settleCh (returning after 0.3s instead of waiting for the 6s timeout).
	time.Sleep(450 * time.Millisecond)
	select {
	case got := <-done:
		t.Fatalf("watch_comments returned early for withdrawn comments: %#v", got)
	default:
	}

	c3Resp := do(t, e.h, http.MethodPost, "/v1/documents/"+e.doc.ID+"/comments",
		`{"version_id":"`+e.ver.ID+`","body":"Real follow-up after stopSettle","anchor":{"quote":"Latency budget is 200ms."}}`,
		map[string]string{"Cookie": e.cookie, "Origin": mcpTestOrigin, "Content-Type": "application/json"})
	assertStatus(t, c3Resp, http.StatusCreated)
	var c3 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(c3Resp.Body.Bytes(), &c3)

	select {
	case got := <-done:
		if time.Since(started) > 3*time.Second {
			t.Fatalf("watch_comments stalled until timeout (%s) instead of re-arming settleCh", time.Since(started))
		}
		if got["status"] != "feedback" {
			t.Fatalf("expected status=feedback for 3rd comment, got %#v", got)
		}
		threads, _ := got["threads"].([]any)
		if len(threads) != 1 {
			t.Fatalf("expected only the 3rd surviving thread (got %d): %#v", len(threads), threads)
		}
		t0, _ := threads[0].(map[string]any)
		if t0["id"] != c3.ID {
			t.Fatalf("expected thread %s, got %#v", c3.ID, t0["id"])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for watch_comments settle timer to re-arm after stopSettle")
	}
}
