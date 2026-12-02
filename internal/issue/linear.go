package issue

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type LinearProvider struct {
	Client  *http.Client
	BaseURL string
}

func NewLinearProvider(client *http.Client) *LinearProvider {
	return &LinearProvider{Client: client, BaseURL: "https://api.linear.app/graphql"}
}
func (p *LinearProvider) Describe() Descriptor {
	return Descriptor{ID: "linear", Name: "Linear", Version: "1.0.0", ProtocolVersion: 1, Capabilities: []string{Read, IncrementalSync, CommentsRead, CommentsWrite, Transition}}
}
func (p *LinearProvider) query(ctx context.Context, c Connection, query string, variables map[string]any, out any, mutation bool) error {
	for attempt := 0; attempt < 3; attempt++ {
		var envelope struct {
			Data   json.RawMessage `json:"data"`
			Errors []struct {
				Extensions struct {
					Code string `json:"code"`
				} `json:"extensions"`
			} `json:"errors"`
		}
		header, err := requestJSON(ctx, p.Client, "POST", p.BaseURL, c.Token, map[string]any{"query": query, "variables": variables}, &envelope, false)
		retry := false
		if err != nil {
			var pe *ProviderError
			retry = !mutation && (!errors.As(err, &pe) || pe.Status == 429 || pe.Status >= 500)
		} else if len(envelope.Errors) > 0 {
			code := envelope.Errors[0].Extensions.Code
			retry = !mutation && (code == "RATELIMITED" || code == "RATE_LIMITED")
			err = errors.New("Linear query failed; check connection permissions and source configuration")
			if retry {
				err = &ProviderError{Status: 429, RetryAfter: rateLimitDelay(header)}
			}
		} else {
			if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
				return errors.New("invalid Linear API data")
			}
			if err = json.Unmarshal(envelope.Data, out); err != nil {
				return errors.New("invalid Linear API response")
			}
			return nil
		}
		if !retry || attempt == 2 {
			return err
		}
		delay := time.Duration(attempt+1) * time.Second
		var pe *ProviderError
		if errors.As(err, &pe) && pe.RetryAfter > delay {
			delay = pe.RetryAfter
		}
		if delay > 30*time.Second {
			return err
		}
		if err = waitRetry(ctx, delay); err != nil {
			return err
		}
	}
	return errors.New("Linear request exhausted retries")
}

type linearPageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

func (p *LinearProvider) ValidateConnection(ctx context.Context, c Connection) (Validation, error) {
	var data struct {
		Viewer struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"viewer"`
	}
	err := p.query(ctx, c, `query { viewer { id name } }`, nil, &data, false)
	caps := []string{Read, IncrementalSync, CommentsRead}
	if c.AllowWrite {
		caps = append(caps, CommentsWrite, Transition)
	}
	return Validation{Account: UserRef{ID: data.Viewer.ID, Name: data.Viewer.Name}, Capabilities: caps}, err
}
func (p *LinearProvider) ListScopes(ctx context.Context, c Connection) ([]Scope, error) {
	out := []Scope{}
	for _, kind := range []string{"teams", "projects"} {
		cursor := ""
		seen := map[string]bool{}
		for pages := 0; pages < 10000; pages++ {
			if seen[cursor] {
				return nil, errors.New("Linear scope cursor repeated")
			}
			seen[cursor] = true
			var data map[string]struct {
				Nodes []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"nodes"`
				PageInfo linearPageInfo `json:"pageInfo"`
			}
			err := p.query(ctx, c, `query($after:String){ `+kind+`(first:100,after:$after) { nodes { id name } pageInfo { hasNextPage endCursor } } }`, map[string]any{"after": nullable(cursor)}, &data, false)
			if err != nil {
				return nil, err
			}
			connection, ok := data[kind]
			if !ok {
				return nil, errors.New("Linear scopes missing from response")
			}
			for _, node := range connection.Nodes {
				scopeKind := "team"
				if kind == "projects" {
					scopeKind = "project"
				}
				out = append(out, Scope{ConnectionID: c.ID, ExternalID: node.ID, Name: node.Name, Kind: scopeKind, Enabled: true})
			}
			if !connection.PageInfo.HasNextPage {
				break
			}
			if connection.PageInfo.EndCursor == "" {
				return nil, errors.New("Linear scope pagination cursor missing")
			}
			cursor = connection.PageInfo.EndCursor
		}
	}
	return out, nil
}
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

const linearIssueFields = `id identifier title description url priority createdAt updatedAt archivedAt state { id name type } assignee { id name } labels { nodes { id name color } } team { id key name states { nodes { id name type } } } project { id name }`

type linearState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}
type linearIssue struct {
	ID          string      `json:"id"`
	Identifier  string      `json:"identifier"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	URL         string      `json:"url"`
	Priority    int         `json:"priority"`
	CreatedAt   string      `json:"createdAt"`
	UpdatedAt   string      `json:"updatedAt"`
	ArchivedAt  *string     `json:"archivedAt"`
	State       linearState `json:"state"`
	Assignee    *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"assignee"`
	Labels struct {
		Nodes []LabelRef `json:"nodes"`
	} `json:"labels"`
	Team struct {
		ID     string `json:"id"`
		Key    string `json:"key"`
		Name   string `json:"name"`
		States struct {
			Nodes []linearState `json:"nodes"`
		} `json:"states"`
	} `json:"team"`
	Project *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
}

func (v linearIssue) normalize() Issue {
	status := "open"
	switch v.State.Type {
	case "started":
		status = "in_progress"
	case "completed":
		status = "completed"
	case "canceled":
		status = "canceled"
	}
	labels := v.Labels.Nodes
	if labels == nil {
		labels = []LabelRef{}
	}
	i := Issue{ExternalID: v.ID, Identifier: v.Identifier, Title: v.Title, Description: v.Description, URL: v.URL, Status: status, RemoteStatus: v.State.Name, Priority: &v.Priority, Assignees: []UserRef{}, Labels: labels, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Available: true, Metadata: map[string]any{"state_id": v.State.ID, "state_type": v.State.Type, "team_id": v.Team.ID, "team_key": v.Team.Key, "workflow_states": v.Team.States.Nodes}}
	options := []map[string]string{}
	for _, state := range v.Team.States.Nodes {
		options = append(options, map[string]string{"id": state.ID, "name": state.Name})
	}
	i.Metadata["transition_options"] = options
	if v.Assignee != nil {
		i.Assignees = append(i.Assignees, UserRef{ID: v.Assignee.ID, Name: v.Assignee.Name})
	}
	if v.Project != nil {
		i.Metadata["project_id"] = v.Project.ID
		i.Metadata["project_name"] = v.Project.Name
	}
	if v.ArchivedAt != nil {
		i.Metadata["archived_at"] = *v.ArchivedAt
	}
	return i
}
func (p *LinearProvider) SyncIssues(ctx context.Context, c Connection, req SyncRequest) (SyncPage, error) {
	if req.Scope.Kind != "team" && req.Scope.Kind != "project" {
		return SyncPage{}, errors.New("Linear scope must be team or project")
	}
	filter := map[string]any{req.Scope.Kind: map[string]any{"id": map[string]string{"eq": req.Scope.ExternalID}}}
	if req.Since != "" {
		filter["updatedAt"] = map[string]string{"gte": req.Since}
	}
	var data struct {
		Issues struct {
			Nodes    []linearIssue  `json:"nodes"`
			PageInfo linearPageInfo `json:"pageInfo"`
		} `json:"issues"`
	}
	err := p.query(ctx, c, `query($after:String,$filter:IssueFilter){issues(first:100,after:$after,filter:$filter,orderBy:createdAt,includeArchived:true){nodes{`+linearIssueFields+`}pageInfo{hasNextPage endCursor}}}`, map[string]any{"after": nullable(req.Cursor), "filter": filter}, &data, false)
	if err != nil {
		return SyncPage{}, err
	}
	out := SyncPage{Issues: []Issue{}}
	for _, v := range data.Issues.Nodes {
		out.Issues = append(out.Issues, v.normalize())
	}
	if data.Issues.PageInfo.HasNextPage {
		if data.Issues.PageInfo.EndCursor == "" {
			return SyncPage{}, errors.New("Linear issue pagination cursor missing")
		}
		out.NextCursor = data.Issues.PageInfo.EndCursor
	}
	return out, nil
}
func (p *LinearProvider) GetIssue(ctx context.Context, c Connection, id string) (Issue, error) {
	var data struct {
		Issue *linearIssue `json:"issue"`
	}
	err := p.query(ctx, c, `query($id:String!){issue(id:$id){`+linearIssueFields+`}}`, map[string]any{"id": id}, &data, false)
	if err != nil {
		return Issue{}, err
	}
	if data.Issue == nil {
		return Issue{}, &ProviderError{Status: 404}
	}
	return data.Issue.normalize(), nil
}

type linearComment struct {
	ID        string `json:"id"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
	User      struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"user"`
}

func (c linearComment) normalize() Comment {
	return Comment{ID: c.ID, Body: c.Body, CreatedAt: c.CreatedAt, Author: UserRef{ID: c.User.ID, Name: c.User.Name}}
}
func (p *LinearProvider) ListComments(ctx context.Context, c Connection, id string) ([]Comment, error) {
	out := []Comment{}
	cursor := ""
	seen := map[string]bool{}
	for pages := 0; pages < 10000; pages++ {
		if seen[cursor] {
			return nil, errors.New("Linear comment cursor repeated")
		}
		seen[cursor] = true
		var data struct {
			Issue *struct {
				Comments struct {
					Nodes    []linearComment `json:"nodes"`
					PageInfo linearPageInfo  `json:"pageInfo"`
				} `json:"comments"`
			} `json:"issue"`
		}
		err := p.query(ctx, c, `query($id:String!,$after:String){issue(id:$id){comments(first:100,after:$after){nodes{id body createdAt user{id name}}pageInfo{hasNextPage endCursor}}}}`, map[string]any{"id": id, "after": nullable(cursor)}, &data, false)
		if err != nil {
			return nil, err
		}
		if data.Issue == nil {
			return nil, &ProviderError{Status: 404}
		}
		for _, v := range data.Issue.Comments.Nodes {
			out = append(out, v.normalize())
		}
		if !data.Issue.Comments.PageInfo.HasNextPage {
			return out, nil
		}
		if data.Issue.Comments.PageInfo.EndCursor == "" {
			return nil, errors.New("Linear comment pagination cursor missing")
		}
		cursor = data.Issue.Comments.PageInfo.EndCursor
	}
	return nil, errors.New("Linear comment pagination limit exceeded")
}
func (p *LinearProvider) CreateComment(ctx context.Context, c Connection, id, body string) (Comment, error) {
	var data struct {
		CommentCreate struct {
			Success bool          `json:"success"`
			Comment linearComment `json:"comment"`
		} `json:"commentCreate"`
	}
	err := p.query(ctx, c, `mutation($input:CommentCreateInput!){commentCreate(input:$input){success comment{id body createdAt user{id name}}}}`, map[string]any{"input": map[string]string{"issueId": id, "body": body}}, &data, true)
	if err == nil && !data.CommentCreate.Success {
		err = errors.New("Linear comment creation was not confirmed")
	}
	return data.CommentCreate.Comment.normalize(), err
}
func (p *LinearProvider) TransitionIssue(ctx context.Context, c Connection, id, state string) (Issue, error) {
	if strings.TrimSpace(state) == "" {
		return Issue{}, errors.New("Linear workflow state ID is required")
	}
	var data struct {
		IssueUpdate struct {
			Success bool        `json:"success"`
			Issue   linearIssue `json:"issue"`
		} `json:"issueUpdate"`
	}
	err := p.query(ctx, c, `mutation($id:String!,$input:IssueUpdateInput!){issueUpdate(id:$id,input:$input){success issue{`+linearIssueFields+`}}}`, map[string]any{"id": id, "input": map[string]string{"stateId": state}}, &data, true)
	if err == nil && !data.IssueUpdate.Success {
		err = errors.New("Linear state update was not confirmed")
	}
	return data.IssueUpdate.Issue.normalize(), err
}
