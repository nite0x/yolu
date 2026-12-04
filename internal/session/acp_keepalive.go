package session

import (
	"context"
	"strings"
	"sync"
	"time"

	"worktree-hub/internal/acp"
	"worktree-hub/internal/model"
)

const (
	defaultACPIdleTTL   = 10 * time.Minute
	defaultACPIdleLimit = 4
)

type idleACPSession struct {
	provider  string
	sessionID string
	cwd       string
	flagsKey  string
	client    acp.Client
	cancel    context.CancelFunc
	catalog   acp.OptionCatalog
	turnSeq   int
	timer     *time.Timer
	lastUsed  time.Time
}

// acpSessionPool keeps per-conversation ACP subprocesses warm across turns so
// follow-up turns skip cold backend boot and session/load replay. Parked
// connections are evicted on idle timeout, LRU overflow, flag/cwd changes,
// archival, or service shutdown.
type acpSessionPool struct {
	mu     sync.Mutex
	idle   map[string]*idleACPSession
	closed bool
	ttl    time.Duration
	limit  int
}

func acpFlagsKey(flags []string) string {
	return strings.Join(flags, "\x00")
}

func (p *acpSessionPool) idleTTL() time.Duration {
	if p.ttl > 0 {
		return p.ttl
	}
	return defaultACPIdleTTL
}

func (p *acpSessionPool) idleLimit() int {
	if p.limit > 0 {
		return p.limit
	}
	return defaultACPIdleLimit
}

func (p *acpSessionPool) take(sessionID, provider, cwd, flagsKey string) (*idleACPSession, bool) {
	p.mu.Lock()
	entry := p.idle[sessionID]
	if entry != nil {
		delete(p.idle, sessionID)
		if entry.timer != nil {
			entry.timer.Stop()
			entry.timer = nil
		}
	}
	p.mu.Unlock()
	if entry == nil {
		return nil, false
	}
	if entry.provider != provider || entry.cwd != cwd || entry.flagsKey != flagsKey || !acp.ClientAlive(entry.client) {
		closeIdleACPSession(entry)
		return nil, false
	}
	return entry, true
}

func (p *acpSessionPool) park(entry *idleACPSession) {
	if entry == nil || entry.client == nil {
		return
	}
	var toClose []*idleACPSession

	p.mu.Lock()
	if p.closed || !acp.ClientAlive(entry.client) {
		p.mu.Unlock()
		closeIdleACPSession(entry)
		return
	}
	if p.idle == nil {
		p.idle = make(map[string]*idleACPSession)
	}
	if prev := p.idle[entry.sessionID]; prev != nil {
		delete(p.idle, entry.sessionID)
		if prev.timer != nil {
			prev.timer.Stop()
			prev.timer = nil
		}
		toClose = append(toClose, prev)
	}
	limit := p.idleLimit()
	for len(p.idle) >= limit {
		var oldest *idleACPSession
		for _, candidate := range p.idle {
			if oldest == nil || candidate.lastUsed.Before(oldest.lastUsed) {
				oldest = candidate
			}
		}
		if oldest == nil {
			break
		}
		delete(p.idle, oldest.sessionID)
		if oldest.timer != nil {
			oldest.timer.Stop()
			oldest.timer = nil
		}
		toClose = append(toClose, oldest)
	}
	entry.lastUsed = time.Now()
	entry.timer = time.AfterFunc(p.idleTTL(), func() { p.expire(entry) })
	p.idle[entry.sessionID] = entry
	p.mu.Unlock()

	for _, evicted := range toClose {
		closeIdleACPSession(evicted)
	}
}

func (p *acpSessionPool) expire(target *idleACPSession) {
	p.mu.Lock()
	if p.idle[target.sessionID] != target {
		p.mu.Unlock()
		return
	}
	delete(p.idle, target.sessionID)
	target.timer = nil
	p.mu.Unlock()

	closeIdleACPSession(target)
}

func (p *acpSessionPool) evict(sessionID string) {
	p.mu.Lock()
	entry := p.idle[sessionID]
	if entry != nil {
		delete(p.idle, sessionID)
		if entry.timer != nil {
			entry.timer.Stop()
			entry.timer = nil
		}
	}
	p.mu.Unlock()
	if entry != nil {
		closeIdleACPSession(entry)
	}
}

func (p *acpSessionPool) closeAll(ctx context.Context) {
	p.mu.Lock()
	p.closed = true
	entries := make([]*idleACPSession, 0, len(p.idle))
	for id, entry := range p.idle {
		delete(p.idle, id)
		if entry.timer != nil {
			entry.timer.Stop()
			entry.timer = nil
		}
		entries = append(entries, entry)
	}
	p.mu.Unlock()
	if len(entries) == 0 {
		return
	}
	done := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		for _, entry := range entries {
			wg.Add(1)
			go func(e *idleACPSession) {
				defer wg.Done()
				closeIdleACPSession(e)
			}(entry)
		}
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func closeIdleACPSession(entry *idleACPSession) {
	if entry == nil {
		return
	}
	if entry.client != nil {
		acp.CloseSession(entry.client, entry.sessionID, entry.provider != model.ProviderCursor && acp.ClientAlive(entry.client))
	}
	if entry.cancel != nil {
		entry.cancel()
	}
}
