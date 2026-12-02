// Package issue owns external tracker identities, local caches and source adapters.
// It never owns task, agent or conversation execution state.
package issue

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

const ProtocolVersion = 1
const (
	Read            = "issue.read"
	IncrementalSync = "incremental_sync"
	CommentsRead    = "comment.read"
	CommentsWrite   = "comment.create"
	Transition      = "issue.transition"
)

type Descriptor struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	Version         string         `json:"version"`
	ProtocolVersion int            `json:"protocol_version"`
	Capabilities    []string       `json:"capabilities"`
	Configuration   map[string]any `json:"configuration,omitempty"`
	External        bool           `json:"external,omitempty"`
}
type Connection struct {
	ID                  string         `json:"id"`
	ProviderID          string         `json:"provider_id"`
	Name                string         `json:"name"`
	CredentialRef       string         `json:"credential_ref,omitempty"`
	Enabled             bool           `json:"enabled"`
	AllowWrite          bool           `json:"allow_write"`
	SyncIntervalSeconds int            `json:"sync_interval_seconds"`
	Config              map[string]any `json:"config"`
	CreatedAt           string         `json:"created_at"`
	UpdatedAt           string         `json:"updated_at"`
	Token               string         `json:"-"`
	removedAt           string
}
type Scope struct {
	ID           string `json:"id"`
	ConnectionID string `json:"connection_id"`
	ExternalID   string `json:"external_id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Enabled      bool   `json:"enabled"`
}
type UserRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}
type LabelRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}
type Issue struct {
	ID           string         `json:"id"`
	ConnectionID string         `json:"connection_id"`
	ExternalID   string         `json:"external_id"`
	Identifier   string         `json:"identifier"`
	Title        string         `json:"title"`
	Description  string         `json:"description"`
	URL          string         `json:"url"`
	Status       string         `json:"status"`
	RemoteStatus string         `json:"remote_status"`
	Priority     *int           `json:"priority,omitempty"`
	Assignees    []UserRef      `json:"assignees"`
	Labels       []LabelRef     `json:"labels"`
	CreatedAt    string         `json:"created_at"`
	UpdatedAt    string         `json:"updated_at"`
	SyncedAt     string         `json:"synced_at"`
	Available    bool           `json:"available"`
	Metadata     map[string]any `json:"metadata"`
}
type Comment struct {
	ID        string  `json:"id"`
	Body      string  `json:"body"`
	Author    UserRef `json:"author"`
	CreatedAt string  `json:"created_at"`
	URL       string  `json:"url,omitempty"`
}
type Validation struct {
	Account      UserRef  `json:"account"`
	Capabilities []string `json:"capabilities"`
}
type SyncRequest struct {
	Scope  Scope  `json:"scope"`
	Cursor string `json:"cursor"`
	Since  string `json:"since"`
}
type SyncPage struct {
	Issues     []Issue `json:"issues"`
	NextCursor string  `json:"next_cursor"`
}
type SyncState struct {
	ConnectionID    string `json:"connection_id"`
	ScopeID         string `json:"scope_id"`
	Status          string `json:"status"`
	Cursor          string `json:"cursor"`
	Since           string `json:"since"`
	WindowStartedAt string `json:"window_started_at"`
	LastSyncedAt    string `json:"last_synced_at"`
	LastFullSyncAt  string `json:"last_full_sync_at"`
	Error           string `json:"error,omitempty"`
	NextRetryAt     string `json:"next_retry_at,omitempty"`
	FailureCount    int    `json:"failure_count"`
}

// Provider operations receive an ephemeral credential. Providers must never log it.
// SyncIssues returns exactly one page; only the sync engine commits its cursor.
type Provider interface {
	Describe() Descriptor
	ValidateConnection(context.Context, Connection) (Validation, error)
	ListScopes(context.Context, Connection) ([]Scope, error)
	SyncIssues(context.Context, Connection, SyncRequest) (SyncPage, error)
	GetIssue(context.Context, Connection, string) (Issue, error)
}
type CommentReader interface {
	ListComments(context.Context, Connection, string) ([]Comment, error)
}
type CommentWriter interface {
	CreateComment(context.Context, Connection, string, string) (Comment, error)
}
type StateWriter interface {
	TransitionIssue(context.Context, Connection, string, string) (Issue, error)
}
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

func NewRegistry() *Registry { return &Registry{providers: map[string]Provider{}} }
func (r *Registry) Register(p Provider) error {
	d := p.Describe()
	if d.ID == "" || d.Name == "" || d.ProtocolVersion != ProtocolVersion || !HasCapability(d, Read) {
		return fmt.Errorf("invalid provider descriptor")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.providers[d.ID]; ok {
		return fmt.Errorf("provider already registered: %s", d.ID)
	}
	r.providers[d.ID] = p
	return nil
}
func (r *Registry) Get(id string) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p := r.providers[id]
	if p == nil {
		return nil, fmt.Errorf("provider unavailable: %s", id)
	}
	return p, nil
}
func (r *Registry) Descriptors() []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []Descriptor{}
	for _, p := range r.providers {
		out = append(out, p.Describe())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func HasCapability(d Descriptor, capability string) bool {
	for _, c := range d.Capabilities {
		if c == capability {
			return true
		}
	}
	return false
}
