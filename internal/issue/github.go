package issue

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type GitHubProvider struct {
	Client  *http.Client
	BaseURL string
}

func NewGitHubProvider(client *http.Client) *GitHubProvider {
	return &GitHubProvider{Client: client, BaseURL: "https://api.github.com"}
}
func (p *GitHubProvider) Describe() Descriptor {
	return Descriptor{ID: "github", Name: "GitHub", Version: "1.0.0", ProtocolVersion: 1, Capabilities: []string{Read, IncrementalSync, CommentsRead, CommentsWrite, Transition}}
}
func (p *GitHubProvider) request(ctx context.Context, c Connection, method, path string, body, out any) (http.Header, error) {
	return requestJSON(ctx, p.Client, method, strings.TrimRight(p.BaseURL, "/")+path, c.Token, body, out, true)
}

type githubUser struct {
	ID      int64  `json:"id"`
	Login   string `json:"login"`
	HTMLURL string `json:"html_url"`
}

func (u githubUser) ref() UserRef {
	return UserRef{ID: strconv.FormatInt(u.ID, 10), Name: u.Login, URL: u.HTMLURL}
}
func (p *GitHubProvider) ValidateConnection(ctx context.Context, c Connection) (Validation, error) {
	var user githubUser
	_, err := p.request(ctx, c, "GET", "/user", nil, &user)
	caps := []string{Read, IncrementalSync, CommentsRead}
	if c.AllowWrite {
		caps = append(caps, CommentsWrite, Transition)
	}
	return Validation{Account: user.ref(), Capabilities: caps}, err
}
func (p *GitHubProvider) ListScopes(ctx context.Context, c Connection) ([]Scope, error) {
	out := []Scope{}
	for page := 1; page <= 10000; page++ {
		var repositories []struct {
			FullName  string `json:"full_name"`
			Archived  bool   `json:"archived"`
			HasIssues bool   `json:"has_issues"`
		}
		header, err := p.request(ctx, c, "GET", fmt.Sprintf("/user/repos?per_page=100&page=%d&sort=full_name", page), nil, &repositories)
		if err != nil {
			return nil, err
		}
		for _, repo := range repositories {
			if repo.HasIssues {
				out = append(out, Scope{ConnectionID: c.ID, ExternalID: repo.FullName, Name: repo.FullName, Kind: "repository", Enabled: !repo.Archived})
			}
		}
		if nextPage(header) == "" {
			return out, nil
		}
	}
	return nil, errors.New("repository pagination limit exceeded")
}
func githubRepository(value string) (string, error) {
	parts := strings.Split(value, "/")
	if len(parts) != 2 {
		return "", errors.New("GitHub scope must be owner/repository")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "?#\\\x00") {
			return "", errors.New("invalid GitHub repository")
		}
	}
	return url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]), nil
}
func githubIdentity(external string) (string, string, error) {
	repository, number, ok := strings.Cut(external, "#")
	if !ok {
		return "", "", errors.New("invalid GitHub issue identity")
	}
	path, err := githubRepository(repository)
	if err != nil {
		return "", "", err
	}
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 {
		return "", "", errors.New("invalid GitHub issue number")
	}
	return path, strconv.Itoa(n), nil
}

type githubIssue struct {
	ID          int64        `json:"id"`
	Number      int          `json:"number"`
	Title       string       `json:"title"`
	Body        string       `json:"body"`
	HTMLURL     string       `json:"html_url"`
	State       string       `json:"state"`
	StateReason string       `json:"state_reason"`
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
	PullRequest jsonObject   `json:"pull_request"`
	Assignees   []githubUser `json:"assignees"`
	Labels      []struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Color string `json:"color"`
	} `json:"labels"`
}
type jsonObject map[string]any

func (v githubIssue) normalize(repository string) Issue {
	status := "open"
	if v.State == "closed" {
		status = "completed"
		if v.StateReason == "not_planned" {
			status = "canceled"
		}
	}
	i := Issue{ExternalID: fmt.Sprintf("%s#%d", repository, v.Number), Identifier: fmt.Sprintf("%s#%d", repository, v.Number), Title: v.Title, Description: v.Body, URL: v.HTMLURL, Status: status, RemoteStatus: v.State, Assignees: []UserRef{}, Labels: []LabelRef{}, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Available: true, Metadata: map[string]any{"repository": repository, "number": v.Number, "github_id": v.ID, "state_reason": v.StateReason, "transition_options": []map[string]string{{"id": "open", "name": "Open"}, {"id": "closed", "name": "Closed"}}}}
	for _, u := range v.Assignees {
		i.Assignees = append(i.Assignees, u.ref())
	}
	for _, l := range v.Labels {
		i.Labels = append(i.Labels, LabelRef{ID: strconv.FormatInt(l.ID, 10), Name: l.Name, Color: l.Color})
	}
	return i
}
func (p *GitHubProvider) SyncIssues(ctx context.Context, c Connection, request SyncRequest) (SyncPage, error) {
	repository, err := githubRepository(request.Scope.ExternalID)
	if err != nil {
		return SyncPage{}, err
	}
	page := 1
	if request.Cursor != "" {
		page, err = strconv.Atoi(request.Cursor)
		if err != nil || page < 1 {
			return SyncPage{}, errors.New("invalid GitHub sync cursor")
		}
	}
	query := url.Values{"state": {"all"}, "per_page": {"100"}, "page": {strconv.Itoa(page)}, "sort": {"created"}, "direction": {"asc"}}
	if request.Since != "" {
		query.Set("since", request.Since)
	}
	var remote []githubIssue
	header, err := p.request(ctx, c, "GET", "/repos/"+repository+"/issues?"+query.Encode(), nil, &remote)
	if err != nil {
		return SyncPage{}, err
	}
	out := SyncPage{Issues: []Issue{}}
	for _, i := range remote {
		if i.PullRequest != nil {
			continue
		}
		out.Issues = append(out.Issues, i.normalize(request.Scope.ExternalID))
	}
	if nextPage(header) != "" {
		out.NextCursor = strconv.Itoa(page + 1)
	}
	return out, nil
}
func (p *GitHubProvider) GetIssue(ctx context.Context, c Connection, external string) (Issue, error) {
	repository, number, err := githubIdentity(external)
	if err != nil {
		return Issue{}, err
	}
	var remote githubIssue
	_, err = p.request(ctx, c, "GET", "/repos/"+repository+"/issues/"+number, nil, &remote)
	if err != nil {
		return Issue{}, err
	}
	if remote.PullRequest != nil {
		return Issue{}, errors.New("pull requests are not issue source records")
	}
	raw, _, _ := strings.Cut(external, "#")
	return remote.normalize(raw), nil
}
func (p *GitHubProvider) ListComments(ctx context.Context, c Connection, external string) ([]Comment, error) {
	repository, number, err := githubIdentity(external)
	if err != nil {
		return nil, err
	}
	out := []Comment{}
	for page := 1; page <= 10000; page++ {
		var remote []struct {
			ID        int64      `json:"id"`
			Body      string     `json:"body"`
			User      githubUser `json:"user"`
			CreatedAt string     `json:"created_at"`
			HTMLURL   string     `json:"html_url"`
		}
		header, err := p.request(ctx, c, "GET", fmt.Sprintf("/repos/%s/issues/%s/comments?per_page=100&page=%d", repository, number, page), nil, &remote)
		if err != nil {
			return nil, err
		}
		for _, v := range remote {
			out = append(out, Comment{ID: strconv.FormatInt(v.ID, 10), Body: v.Body, Author: v.User.ref(), CreatedAt: v.CreatedAt, URL: v.HTMLURL})
		}
		if nextPage(header) == "" {
			return out, nil
		}
	}
	return nil, errors.New("comment pagination limit exceeded")
}
func (p *GitHubProvider) CreateComment(ctx context.Context, c Connection, external, body string) (Comment, error) {
	repository, number, err := githubIdentity(external)
	if err != nil {
		return Comment{}, err
	}
	var remote struct {
		ID        int64      `json:"id"`
		Body      string     `json:"body"`
		User      githubUser `json:"user"`
		CreatedAt string     `json:"created_at"`
		HTMLURL   string     `json:"html_url"`
	}
	_, err = p.request(ctx, c, "POST", "/repos/"+repository+"/issues/"+number+"/comments", map[string]string{"body": body}, &remote)
	return Comment{ID: strconv.FormatInt(remote.ID, 10), Body: remote.Body, Author: remote.User.ref(), CreatedAt: remote.CreatedAt, URL: remote.HTMLURL}, err
}
func (p *GitHubProvider) TransitionIssue(ctx context.Context, c Connection, external, status string) (Issue, error) {
	if status != "open" && status != "closed" {
		return Issue{}, errors.New("GitHub state must be open or closed")
	}
	repository, number, err := githubIdentity(external)
	if err != nil {
		return Issue{}, err
	}
	var remote githubIssue
	_, err = p.request(ctx, c, "PATCH", "/repos/"+repository+"/issues/"+number, map[string]string{"state": status}, &remote)
	raw, _, _ := strings.Cut(external, "#")
	return remote.normalize(raw), err
}
