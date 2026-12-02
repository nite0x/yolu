package issue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGitHubProviderPaginationExcludesPullRequestsAndKeepsRemoteState(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer private-token" {
			t.Error("missing server credential")
		}
		switch r.URL.Path {
		case "/user":
			writeTestJSON(w, map[string]any{"id": 1, "login": "developer"})
		case "/user/repos":
			if r.URL.Query().Get("page") == "1" {
				w.Header().Set("Link", `<https://api.github.com/user/repos?page=2>; rel="next"`)
				writeTestJSON(w, []any{map[string]any{"full_name": "org/repo", "has_issues": true}, map[string]any{"full_name": "org/noissues", "has_issues": false}})
			} else {
				writeTestJSON(w, []any{})
			}
		case "/repos/org/repo/issues":
			q := r.URL.Query()
			if q.Get("since") != "2026-01-01T00:00:00Z" || q.Get("state") != "all" || q.Get("sort") != "created" {
				t.Errorf("incorrect incremental request %v", q)
			}
			if q.Get("page") == "1" {
				w.Header().Set("Link", `<https://attacker.invalid/steal?page=2>; rel="next"`)
				writeTestJSON(w, []any{map[string]any{"id": 100, "number": 1, "title": "Task", "body": "Requirement", "state": "closed", "state_reason": "not_planned", "created_at": "2026-01-01T00:00:00Z", "updated_at": "2026-01-02T00:00:00Z"}, map[string]any{"id": 101, "number": 2, "title": "PR", "pull_request": map[string]any{"url": "url"}}})
			} else {
				writeTestJSON(w, []any{})
			}
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	p := NewGitHubProvider(server.Client())
	p.BaseURL = server.URL
	c := Connection{Token: "private-token"}
	validation, err := p.ValidateConnection(context.Background(), c)
	if err != nil || validation.Account.Name != "developer" {
		t.Fatalf("validation %v %v", validation, err)
	}
	scopes, err := p.ListScopes(context.Background(), c)
	if err != nil || len(scopes) != 1 {
		t.Fatalf("repository scopes %v %v", scopes, err)
	}
	req := SyncRequest{Scope: Scope{ExternalID: "org/repo"}, Since: "2026-01-01T00:00:00Z"}
	page, err := p.SyncIssues(context.Background(), c, req)
	if err != nil || len(page.Issues) != 1 || page.NextCursor != "2" {
		t.Fatalf("page normalization %v %v", page, err)
	}
	i := page.Issues[0]
	if i.RemoteStatus != "closed" || i.Status != "canceled" || i.Metadata["state_reason"] != "not_planned" {
		t.Fatalf("remote semantics lost %+v", i)
	}
	req.Cursor = page.NextCursor
	if _, err = p.SyncIssues(context.Background(), c, req); err != nil {
		t.Fatal(err)
	}
	if calls != 5 {
		t.Fatalf("unexpected requests %d", calls)
	}
}
func TestProviderRateLimitAndRedirectDoNotLeakCredential(t *testing.T) {
	var stolen bool
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { stolen = true; w.WriteHeader(200) }))
	defer attacker.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, attacker.URL, 302)
			return
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
	}))
	defer source.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := requestJSON(ctx, source.Client(), "GET", source.URL+"/limit", "secret", nil, &map[string]any{}, true)
	var remote *ProviderError
	if !errors.As(err, &remote) || remote.Status != 429 {
		t.Fatalf("rate limit discarded %v", err)
	}
	_, err = requestJSON(ctx, source.Client(), "GET", source.URL+"/redirect", "secret", nil, &map[string]any{}, true)
	if err == nil || stolen {
		t.Fatal("credential-bearing redirect was followed")
	}
}
func TestLinearProviderFiltersPaginationAndPreservesWorkflow(t *testing.T) {
	var sawSecondPage bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "linear-token" {
			t.Error("invalid Linear transport")
		}
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(req.Query, "viewer") {
			writeTestJSON(w, map[string]any{"data": map[string]any{"viewer": map[string]any{"id": "user", "name": "Developer"}}})
			return
		}
		if strings.Contains(req.Query, "issues(first:") {
			filter := req.Variables["filter"].(map[string]any)
			if filter["updatedAt"].(map[string]any)["gte"] != "2026-01-01T00:00:00Z" || filter["team"].(map[string]any)["id"].(map[string]any)["eq"] != "team-id" {
				t.Errorf("invalid Linear filter %v", filter)
			}
			if req.Variables["after"] == nil {
				writeTestJSON(w, map[string]any{"data": map[string]any{"issues": map[string]any{"nodes": []any{map[string]any{"id": "issue-id", "identifier": "ENG-1", "title": "Requirement", "description": "Details", "priority": 2, "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-02T00:00:00Z", "state": map[string]any{"id": "state", "name": "In review", "type": "started"}, "team": map[string]any{"id": "team-id", "key": "ENG", "states": map[string]any{"nodes": []any{map[string]any{"id": "state", "name": "In review", "type": "started"}}}}, "labels": map[string]any{"nodes": []any{}}}}, "pageInfo": map[string]any{"hasNextPage": true, "endCursor": "cursor-2"}}}})
			} else {
				sawSecondPage = req.Variables["after"] == "cursor-2"
				writeTestJSON(w, map[string]any{"data": map[string]any{"issues": map[string]any{"nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": false}}}})
			}
			return
		}
		t.Errorf("unexpected GraphQL query %s", req.Query)
	}))
	defer server.Close()
	p := NewLinearProvider(server.Client())
	p.BaseURL = server.URL
	c := Connection{Token: "linear-token"}
	if _, err := p.ValidateConnection(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	req := SyncRequest{Scope: Scope{Kind: "team", ExternalID: "team-id"}, Since: "2026-01-01T00:00:00Z"}
	page, err := p.SyncIssues(context.Background(), c, req)
	if err != nil || len(page.Issues) != 1 {
		t.Fatalf("Linear response %v %v", page, err)
	}
	i := page.Issues[0]
	if i.RemoteStatus != "In review" || i.Status != "in_progress" || i.Metadata["state_id"] != "state" {
		t.Fatalf("workflow semantics lost %+v", i)
	}
	req.Cursor = page.NextCursor
	if _, err = p.SyncIssues(context.Background(), c, req); err != nil || !sawSecondPage {
		t.Fatalf("Linear pagination %v %v", sawSecondPage, err)
	}
}
func writeTestJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Modifying an already fetched issue must not move it across an offset page and
// hide an older unchanged issue behind the next committed incremental watermark.
func TestGitHubPaginationKeepsCreationOrderWhileEarlierIssueChanges(t *testing.T) {
	remote := make([]githubIssue, 110)
	for n := range remote {
		timestamp := time.Date(2026, 1, 1, 0, n, 0, 0, time.UTC).Format(time.RFC3339)
		remote[n] = githubIssue{ID: int64(n + 1), Number: n + 1, Title: fmt.Sprintf("Issue %d", n+1), State: "open", CreatedAt: timestamp, UpdatedAt: timestamp}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ordered := append([]githubIssue{}, remote...)
		field := r.URL.Query().Get("sort")
		sort.Slice(ordered, func(i, j int) bool {
			if field == "updated" {
				return ordered[i].UpdatedAt < ordered[j].UpdatedAt
			}
			return ordered[i].CreatedAt < ordered[j].CreatedAt
		})
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		start := (page - 1) * 100
		end := start + 100
		if end > len(ordered) {
			end = len(ordered)
		}
		if end < len(ordered) {
			w.Header().Set("Link", `<https://api.github.com/repos/org/repo/issues?page=2>; rel="next"`)
		}
		writeTestJSON(w, ordered[start:end])
		if page == 1 {
			remote[0].UpdatedAt = "2026-12-31T23:59:59Z"
		}
	}))
	defer server.Close()
	p := NewGitHubProvider(server.Client())
	p.BaseURL = server.URL
	first, err := p.SyncIssues(context.Background(), Connection{}, SyncRequest{Scope: Scope{ExternalID: "org/repo"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.SyncIssues(context.Background(), Connection{}, SyncRequest{Scope: Scope{ExternalID: "org/repo"}, Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	identities := map[string]bool{}
	for _, page := range []SyncPage{first, second} {
		for _, issue := range page.Issues {
			identities[issue.ExternalID] = true
		}
	}
	if len(identities) != 110 {
		t.Fatalf("concurrent issue edit skipped %d unchanged records", 110-len(identities))
	}
}

func TestLinearReadBackoffPreservesServerRateLimitInsteadOfHammeringAPI(t *testing.T) {
	for _, graphql := range []bool{false, true} {
		t.Run(strconv.FormatBool(graphql), func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if graphql {
					w.Header().Set("X-RateLimit-Requests-Reset", strconv.FormatInt(time.Now().Add(time.Minute).UnixMilli(), 10))
					writeTestJSON(w, map[string]any{"errors": []any{map[string]any{"extensions": map[string]any{"code": "RATELIMITED"}}}})
				} else {
					w.Header().Set("Retry-After", "60")
					w.WriteHeader(429)
				}
			}))
			defer server.Close()
			p := NewLinearProvider(server.Client())
			p.BaseURL = server.URL
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			_, err := p.ValidateConnection(ctx, Connection{})
			var limited *ProviderError
			if !errors.As(err, &limited) || limited.Status != 429 || limited.RetryAfter < 50*time.Second || calls != 1 {
				t.Fatalf("server backoff ignored: requests=%d, error=%v", calls, err)
			}
		})
	}
}
