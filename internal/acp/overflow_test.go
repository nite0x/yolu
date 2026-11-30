package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestEventOverflowDisconnectsInsteadOfDroppingPermission(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &stdioClient{ctx: ctx, cancel: cancel, shutdown: make(chan struct{}), eventWake: make(chan struct{}, 1)}
	c.enqueueEvent(Message{ID: json.RawMessage(`99`), Method: "session/request_permission"})
	for i := 0; i < maxEventQueue; i++ {
		c.enqueueEvent(Message{Method: "session/update"})
	}
	select {
	case <-c.shutdown:
	default:
		t.Fatal("overflow silently discarded a required permission request")
	}
	if !strings.Contains(c.closedError().Error(), "overflow") {
		t.Fatalf("missing overload reason: %v", c.closedError())
	}
	if len(c.eventQueue) > maxEventQueue {
		t.Fatal("unbounded queue")
	}
}
