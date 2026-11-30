package search

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchJSONPreservesSourceAndMessageIdentity(t *testing.T) {
	match := Match{
		Source:  Source{ID: "session", Provider: "codex", Owner: "account"},
		Message: Message{ID: "message", TurnID: "turn", Kind: "assistant"},
		Snippet: "matching text",
	}
	raw, err := json.Marshal(match)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Source  Source  `json:"source"`
		Message Message `json:"message"`
		Snippet string  `json:"snippet"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Source != match.Source || decoded.Message != match.Message || decoded.Snippet != match.Snippet {
		t.Fatalf("match identities lost: %s", raw)
	}
}

func TestSearchSnapshotsChineseAndIsolation(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	cache, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	source := Source{ID: "same-id", Provider: "codex"}
	other := Source{ID: "same-id", Provider: "cursor"}
	cloud := Source{ID: "cloud", Provider: "codex-cloud", Owner: "account-a"}
	save := func(s Source, text string) {
		t.Helper()
		job, needed, err := cache.Begin(ctx, s, 1)
		if err != nil || !needed {
			t.Fatalf("begin: %v %v", needed, err)
		}
		if err := cache.Page(ctx, s, job, []Message{{ID: "m", TurnID: "t", Kind: "assistant", Text: text}, {ID: "tool", Kind: "command", Text: "private command"}}, ""); err != nil {
			t.Fatal(err)
		}
	}
	save(source, "修复登录权限，数据库迁移失败 ERROR_403 /src/auth.ts 100% a_b")
	save(other, "Cursor独立消息")
	save(cloud, "其他账号的登录权限")
	for _, query := range []string{"权", "权限", "登录权限", "数据库迁移", "ERROR_403", "auth.ts", "登录 error_403", "100%", "a_b", "a_", "权 移"} {
		matches, progress, err := cache.Query(ctx, query, []Source{source})
		if err != nil || len(matches) != 1 || progress.Indexed != 1 {
			t.Fatalf("%q: %+v %+v %v", query, matches, progress, err)
		}
		if matches[0].Provider != "codex" || matches[0].Text != "" || !strings.Contains(matches[0].Snippet, "权限") {
			t.Fatal(matches)
		}
	}
	for _, query := range []string{"Cursor", "其他账号", "private command", "权限 missing", "限权", "权权", `" OR *`} {
		matches, _, err := cache.Query(ctx, query, []Source{source})
		if err != nil || len(matches) != 0 {
			t.Fatalf("%q: %+v %v", query, matches, err)
		}
	}
	job, needed, err := cache.Begin(ctx, source, 2)
	if err != nil || !needed {
		t.Fatal(err)
	}
	if err := cache.Page(ctx, source, job, []Message{{ID: "new", Kind: "user", Text: "新的权限设计"}}, "page-2"); err != nil {
		t.Fatal(err)
	}
	matches, _, err := cache.Query(ctx, "新的", []Source{source})
	if err != nil || len(matches) != 0 {
		t.Fatalf("staging exposed: %+v %v", matches, err)
	}
	if err := cache.Fail(ctx, source); err != nil {
		t.Fatal(err)
	}
	matches, progress, err := cache.Query(ctx, "迁移", []Source{source})
	if err != nil || len(matches) != 1 || progress.Failed != 1 {
		t.Fatalf("old snapshot lost: %+v %+v %v", matches, progress, err)
	}
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	cache, err = Open(filepath.Clean(directory))
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	// Expire retry backoff to test restart from the durable page cursor.
	if _, err := cache.db.Exec(`UPDATE sources SET retry_at=0`); err != nil {
		t.Fatal(err)
	}
	resumed, needed, err := cache.Begin(ctx, source, 2)
	if err != nil || !needed || resumed.Generation != job.Generation || resumed.Cursor != "page-2" {
		t.Fatalf("resume %+v %v %v", resumed, needed, err)
	}
	if err := cache.Page(ctx, source, resumed, []Message{{ID: "older", Kind: "assistant", Text: "更早的正文"}}, ""); err != nil {
		t.Fatal(err)
	}
	matches, _, err = cache.Query(ctx, "迁移", []Source{source})
	if err != nil || len(matches) != 0 {
		t.Fatalf("obsolete content: %+v %v", matches, err)
	}
	matches, _, err = cache.Query(ctx, "新的", []Source{source})
	if err != nil || len(matches) != 1 {
		t.Fatalf("replacement lost: %+v %v", matches, err)
	}
	if err := cache.RemoveMissing(ctx, []Source{other, cloud}); err != nil {
		t.Fatal(err)
	}
	matches, _, err = cache.Query(ctx, "权限", []Source{source})
	if err != nil || len(matches) != 0 {
		t.Fatalf("deleted session returned: %+v %v", matches, err)
	}
	if _, err := cache.db.Exec(`INSERT INTO messages_fts(messages_fts,rank) VALUES('integrity-check',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.db.Exec(`INSERT INTO messages_short_fts(messages_short_fts) VALUES('integrity-check')`); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidationRestartsPartialSnapshot(t *testing.T) {
	ctx := context.Background()
	cache, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	source := Source{ID: "s", Provider: "codex"}
	job, _, err := cache.Begin(ctx, source, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Page(ctx, source, job, []Message{{ID: "old", Kind: "user", Text: "old body"}}, "next"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Invalidate(ctx, source); err != nil {
		t.Fatal(err)
	}
	next, needed, err := cache.Begin(ctx, source, 1)
	if err != nil || !needed || next.Generation == job.Generation || next.Cursor != "" {
		t.Fatalf("stale continuation %+v %v %v", next, needed, err)
	}
}
