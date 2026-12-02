package session

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTaskObserverDetachesWithoutStoppingExistingRuntime(t *testing.T) {
	a, _, client, endpoint := chatFixture(t)
	startFakeChat(t, a, endpoint)
	if _, ok := a.TaskTurnSnapshot("session", "other-task-request"); ok {
		t.Fatal("another task request observed the active turn")
	}
	ctx, cancel := context.WithCancel(t.Context())
	observed := make(chan ChatState, 8)
	done := make(chan error, 1)
	go func() {
		done <- a.ObserveTaskTurn(ctx, "session", "request1", func(state ChatState) error {
			observed <- state
			return nil
		})
	}()
	select {
	case state := <-observed:
		if !state.Busy || state.ID != "request1" {
			t.Fatal(state)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("task observer did not attach")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("task observer did not detach")
	}
	if state, ok := a.TaskTurnSnapshot("session", "request1"); !ok || !state.Busy {
		t.Fatal("detaching a task observer stopped the independent conversation")
	}
	go func() {
		done <- a.ObserveTaskTurn(t.Context(), "session", "request1", func(state ChatState) error {
			if !state.Busy {
				observed <- state
			}
			return nil
		})
	}()
	client.event("turn/completed", map[string]any{"turn": map[string]any{"id": "turn", "status": "completed"}})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("task observer did not receive runtime completion")
	}
	select {
	case state := <-observed:
		if state.Status != "completed" || state.TurnID != "turn" || state.Busy {
			t.Fatal(state)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing final runtime snapshot")
	}
}
