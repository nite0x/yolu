package session

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"worktree-hub/internal/acp"
	"worktree-hub/internal/model"
)

type trackedACPClient struct {
	*fakeACPClient
	alive  atomic.Bool
	closed atomic.Bool
	onClose chan struct{}
}

func newTrackedACPClient(cwd, sessionID string) *trackedACPClient {
	f := newFakeACPClient(cwd)
	f.sessionID = sessionID
	c := &trackedACPClient{fakeACPClient: f, onClose: make(chan struct{})}
	c.alive.Store(true)
	return c
}

func (c *trackedACPClient) Alive() bool { return c.alive.Load() && !c.closed.Load() }

func (c *trackedACPClient) Close() {
	if c.closed.CompareAndSwap(false, true) {
		c.alive.Store(false)
		close(c.onClose)
	}
}

func TestACPKeepAliveReusesWarmProcessAcrossTurnsAndReopensOnPermissionChange(t *testing.T) {
	a, q, _, _ := chatFixture(t)
	var opens atomic.Int32
	var clients []*trackedACPClient
	a.openAgy = func(ctx context.Context, flags ...string) (acp.Client, acp.InitializeResult, error) {
		n := opens.Add(1)
		c := newTrackedACPClient(q.Path, "agy-keepalive-session")
		clients = append(clients, c)
		_ = n
		return c, acp.InitializeResult{}, nil
	}

	// Turn 1: CreateSession opens the first process and parks it warm after completion.
	created, err := a.CreateSession(context.Background(), CreateSessionInput{
		Provider:  model.ProviderAgy,
		Cwd:       q.Path,
		Project:   q.ProjectID,
		Text:      "first turn",
		RequestID: "keepalive-1",
		Settings:  TurnSettings{Permission: "ask"},
	})
	if err != nil || created.Status != 202 {
		t.Fatalf("CreateSession failed: %+v %v", created, err)
	}
	awaitSessionRun(t, a, created.SessionID, func(s ChatState) bool { return s.Status == "running" })
	clients[0].promptGate <- acp.PromptResult{StopReason: "end_turn"}
	turn1 := awaitSessionRun(t, a, created.SessionID, func(s ChatState) bool { return !s.Busy })
	if turn1.Status != "completed" || turn1.TurnID != "hist-1" {
		t.Fatalf("unexpected turn 1 state: %+v", turn1)
	}
	if clients[0].closed.Load() {
		t.Fatal("warm ACP client was closed after clean turn 1")
	}

	// Turn 2: Same permission reuses clients[0] with zero session/load calls.
	_, status, err := a.StartTurn(context.Background(), created.SessionID, StartTurnInput{
		Text:      "second turn",
		RequestID: "keepalive-2",
		Settings:  TurnSettings{Permission: "ask"},
	})
	if err != nil || status != 202 {
		t.Fatalf("Turn 2 StartTurn failed: status=%d err=%v", status, err)
	}
	awaitSessionRun(t, a, created.SessionID, func(s ChatState) bool { return s.Status == "running" && s.ID == "keepalive-2" })
	clients[0].promptGate <- acp.PromptResult{StopReason: "end_turn"}
	turn2 := awaitSessionRun(t, a, created.SessionID, func(s ChatState) bool { return !s.Busy && s.ID == "keepalive-2" })
	if turn2.Status != "completed" || turn2.TurnID != "hist-2" {
		t.Fatalf("unexpected turn 2 state: %+v", turn2)
	}
	if opens.Load() != 1 {
		t.Fatalf("expected 1 ACP process open across turns 1-2, got %d", opens.Load())
	}
	clients[0].mu.Lock()
	for _, call := range clients[0].calls {
		if call == "session/load" {
			clients[0].mu.Unlock()
			t.Fatalf("warm turn 2 unexpectedly called session/load: %v", clients[0].calls)
		}
	}
	clients[0].mu.Unlock()

	// Turn 3: Changing permission evicts clients[0] and cold-starts clients[1].
	_, status, err = a.StartTurn(context.Background(), created.SessionID, StartTurnInput{
		Text:      "third turn full access",
		RequestID: "keepalive-3",
		Settings:  TurnSettings{Permission: "full"},
	})
	if err != nil || status != 202 {
		t.Fatalf("Turn 3 StartTurn failed: status=%d err=%v", status, err)
	}
	awaitSessionRun(t, a, created.SessionID, func(s ChatState) bool { return s.Status == "running" && s.ID == "keepalive-3" })
	if !clients[0].closed.Load() {
		t.Fatal("previous idle client was not closed when permission changed")
	}
	if opens.Load() != 2 {
		t.Fatalf("expected 2 ACP process opens after permission change, got %d", opens.Load())
	}
	clients[1].promptGate <- acp.PromptResult{StopReason: "end_turn"}
	awaitSessionRun(t, a, created.SessionID, func(s ChatState) bool { return !s.Busy && s.ID == "keepalive-3" })

	// CloseChats shuts down the remaining parked connection.
	a.CloseChats()
	select {
	case <-clients[1].onClose:
	case <-time.After(2 * time.Second):
		t.Fatal("CloseChats did not close parked ACP client")
	}
}

func TestACPKeepAliveExpiresIdleAndDiscardsDeadClient(t *testing.T) {
	a, q, _, _ := chatFixture(t)
	a.acpIdle.ttl = 80 * time.Millisecond
	a.acpIdle.limit = 2

	c1 := newTrackedACPClient(q.Path, "sess-1")
	c2 := newTrackedACPClient(q.Path, "sess-2")
	c3 := newTrackedACPClient(q.Path, "sess-3")

	// Park 3 sessions with limit=2: oldest (c1) is evicted immediately.
	a.acpIdle.park(&idleACPSession{provider: model.ProviderAgy, sessionID: "sess-1", cwd: q.Path, flagsKey: "ask", client: c1})
	time.Sleep(5 * time.Millisecond)
	a.acpIdle.park(&idleACPSession{provider: model.ProviderAgy, sessionID: "sess-2", cwd: q.Path, flagsKey: "ask", client: c2})
	time.Sleep(5 * time.Millisecond)
	a.acpIdle.park(&idleACPSession{provider: model.ProviderAgy, sessionID: "sess-3", cwd: q.Path, flagsKey: "ask", client: c3})
	if !c1.closed.Load() {
		t.Fatal("oldest idle ACP session was not evicted on LRU limit")
	}

	// Mark c2 dead while parked: take() must discard it and return false.
	c2.alive.Store(false)
	if _, ok := a.acpIdle.take("sess-2", model.ProviderAgy, q.Path, "ask"); ok {
		t.Fatal("take() returned a dead idle ACP client")
	}
	if !c2.closed.Load() {
		t.Fatal("dead idle ACP client was not closed on take()")
	}

	// c3 should expire automatically after ttl.
	select {
	case <-c3.onClose:
	case <-time.After(2 * time.Second):
		t.Fatal("idle ACP client did not expire after TTL")
	}
}

func TestACPKeepAliveEvictedOnArchive(t *testing.T) {
	a, q, _, _ := chatFixture(t)
	rec := model.Session{ID: "agy-archive", Provider: model.ProviderAgy, Name: "Archive me", Cwd: q.Path, Source: model.ProviderAgy}
	if err := a.Execution.Store.SaveSession(rec); err != nil {
		t.Fatal(err)
	}
	c := newTrackedACPClient(q.Path, rec.ID)
	a.acpIdle.park(&idleACPSession{provider: model.ProviderAgy, sessionID: rec.ID, cwd: q.Path, flagsKey: "ask", client: c})

	status, raw := call(t, a, "POST", "/api/sessions/"+rec.ID+"/manage", map[string]any{"action": "archive"})
	if status != 200 {
		t.Fatalf("archive failed: %d %s", status, raw)
	}
	if !c.closed.Load() {
		t.Fatal("archiving conversation did not evict its idle ACP client")
	}
}

func TestACPHistoryLoadWarmsKeepAliveForFollowUpTurn(t *testing.T) {
	a, q, _, _ := chatFixture(t)
	rec := model.Session{ID: "agy-history-warm", Provider: model.ProviderAgy, Name: "History warm", Cwd: q.Path, Source: model.ProviderAgy}
	if err := a.Execution.Store.SaveSession(rec); err != nil {
		t.Fatal(err)
	}
	var opens atomic.Int32
	var client *trackedACPClient
	a.openAgy = func(ctx context.Context, flags ...string) (acp.Client, acp.InitializeResult, error) {
		opens.Add(1)
		client = newTrackedACPClient(q.Path, rec.ID)
		return client, acp.InitializeResult{}, nil
	}

	if _, err := a.readACPSessionHistory(context.Background(), rec); err != nil {
		t.Fatalf("readACPSessionHistory failed: %v", err)
	}
	if client == nil || client.closed.Load() {
		t.Fatal("history load did not park warm ACP client")
	}

	defaults, _ := a.conversationPreferencesForProvider(context.Background(), model.ProviderAgy)
	_, status, err := a.StartTurn(context.Background(), rec.ID, StartTurnInput{
		Text:      "follow up after history load",
		RequestID: "history-warm-1",
		Settings:  TurnSettings{Permission: defaults.Permission},
	})
	if err != nil || status != 202 {
		t.Fatalf("StartTurn failed: status=%d err=%v", status, err)
	}
	awaitSessionRun(t, a, rec.ID, func(s ChatState) bool { return s.Status == "running" && s.ID == "history-warm-1" })
	client.promptGate <- acp.PromptResult{StopReason: "end_turn"}
	awaitSessionRun(t, a, rec.ID, func(s ChatState) bool { return !s.Busy && s.ID == "history-warm-1" })
	if opens.Load() != 1 {
		t.Fatalf("expected StartTurn to reuse history-warmed ACP process, got %d opens", opens.Load())
	}
}
