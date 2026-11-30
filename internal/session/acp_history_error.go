package session

import (
	"context"
	"errors"
	"net"
	"strings"

	"worktree-hub/internal/acp"
)

// Provider lookup failures do not mean the saved Yolu conversation is missing.
// Keep HTTP 503 so readers retain the conversation and can retry or import it
// through the provider's native UI (for example, Antigravity's Other tab).
func acpHistoryErrorCode(err error) string {
	if acp.IsAuthRequired(err) {
		return "history_auth_required"
	}
	message := strings.ToLower(err.Error())
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() ||
		strings.Contains(message, "context deadline exceeded") || strings.Contains(message, "timed out") {
		return "history_timeout"
	}
	var rpc *acp.RPCError
	if errors.As(err, &rpc) && (strings.Contains(message, "session not found") || strings.Contains(message, "conversation not found")) {
		return "history_session_unavailable"
	}
	return "history_unavailable"
}
