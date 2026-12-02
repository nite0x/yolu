package session

import (
	"context"
	"errors"
)

// TaskTurnSnapshot exposes an existing runtime observation without looking up
// native history, creating a provider connection or changing the conversation.
// The request ID prevents a newer turn from being attributed to an older task.
func (a *Service) TaskTurnSnapshot(conversation, requestID string) (ChatState, bool) {
	run := a.ChatFor(conversation)
	if run == nil {
		return ChatState{}, false
	}
	state := run.snapshot()
	return state, state.ID == requestID
}

// ObserveTaskTurn follows the admitted runtime instance, even if the same
// conversation later starts another turn. Cancellation only detaches the
// observer; stopping an agent remains the conversation runtime's operation.
func (a *Service) ObserveTaskTurn(ctx context.Context, conversation, requestID string, emit func(ChatState) error) error {
	run := a.ChatFor(conversation)
	if run == nil {
		return errors.New("task execution is no longer owned by this runtime")
	}
	for {
		run.mu.Lock()
		state := run.snapshotLocked()
		if state.ID != requestID {
			run.mu.Unlock()
			return errors.New("conversation runtime request does not match task execution")
		}
		if run.changed == nil {
			run.changed = make(chan struct{})
		}
		changed := run.changed
		run.mu.Unlock()
		if err := emit(state); err != nil {
			return err
		}
		if !state.Busy {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		case <-run.finished:
			// Read one final snapshot after the driver's cleanup has completed.
			return emit(run.snapshot())
		}
	}
}
