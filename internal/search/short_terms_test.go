package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortTermMigrationPreservesSnapshotsAndCheckpoints(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(directory, "conversation-search.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(schema + `
INSERT INTO sources(session_id,provider,owner,active,generation,version,indexed_version,cursor)
 VALUES('s','codex','','saved','pending',2,1,'older-page');
INSERT INTO messages(rowid,session_id,provider,owner,generation,turn_id,message_id,kind,body) VALUES
 (10,'s','codex','','saved','turn','m','user','历史权限 𠮷😀 100% a_b'),
 (20,'s','codex','','pending','turn','m','user','待发布甲乙');`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	cache, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	source := Source{ID: "s", Provider: "codex"}
	assertCount := func(query string, count int) {
		t.Helper()
		matches, _, err := cache.Query(ctx, query, []Source{source})
		if err != nil || len(matches) != count {
			t.Fatalf("%q: %+v %v", query, matches, err)
		}
	}
	for _, query := range []string{"权", "权限", "𠮷", "😀", "𠮷😀", "%", "a_"} {
		assertCount(query, 1)
	}
	assertCount("甲乙", 0)
	job, needed, err := cache.Begin(ctx, source, 2)
	if err != nil || !needed || job.Generation != "pending" || job.Cursor != "older-page" {
		t.Fatalf("checkpoint changed: %+v %v %v", job, needed, err)
	}
	var text sql.NullString
	if err := cache.db.QueryRow(`SELECT terms FROM messages_short_fts WHERE rowid=10`).Scan(&text); err != nil || text.Valid {
		t.Fatalf("short index retained a content copy: %+v %v", text, err)
	}
	// Reopening must keep the migrated index and the unfinished generation.
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	cache, err = Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	assertCount("权限", 1)
	if _, err := cache.db.Exec(`UPDATE messages SET body='新的丙丁设计' WHERE rowid=10`); err != nil {
		t.Fatal(err)
	}
	assertCount("权限", 0)
	assertCount("丙丁", 1)
	// A repeated page updates the same row and atomically publishes its snapshot.
	if err := cache.Page(ctx, source, job, []Message{{ID: "m", TurnID: "turn", Kind: "user", Text: "最终戊己正文"}}, ""); err != nil {
		t.Fatal(err)
	}
	assertCount("丙丁", 0)
	assertCount("甲乙", 0)
	assertCount("戊己", 1)
	var stale int
	if err := cache.db.QueryRow(`SELECT count(*) FROM messages_short_fts WHERE messages_short_fts MATCH ?`, shortToken("丙丁")).Scan(&stale); err != nil || stale != 0 {
		t.Fatalf("deleted snapshot terms remain: %d %v", stale, err)
	}
	if err := cache.RemoveMissing(ctx, nil); err != nil {
		t.Fatal(err)
	}
	assertCount("戊己", 0)
	if err := cache.db.QueryRow(`SELECT count(*) FROM messages_short_fts`).Scan(&stale); err != nil || stale != 0 {
		t.Fatalf("deleted message index remains: %d %v", stale, err)
	}
}

func TestShortTermMigrationRollsBackOnFailure(t *testing.T) {
	directory := t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(directory, "conversation-search.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if _, err := legacy.Exec(schema + `
INSERT INTO sources(session_id,provider,owner,active) VALUES('s','codex','','saved');
INSERT INTO messages(session_id,provider,owner,generation,turn_id,message_id,kind,body)
 VALUES('s','codex','','saved','turn','m','user',x'61');`); err != nil {
		t.Fatal(err)
	}
	if cache, err := Open(directory); err == nil {
		cache.Close()
		t.Fatal("migration accepted a non-text message")
	}
	var version, tables int
	if err := legacy.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := legacy.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='messages_short_fts'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if version != 0 || tables != 0 {
		t.Fatalf("partial migration committed: version %d, tables %d", version, tables)
	}
	if _, err := legacy.Exec(`UPDATE messages SET body='修复权限'`); err != nil {
		t.Fatal(err)
	}
	cache, err := Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	matches, _, err := cache.Query(context.Background(), "权限", []Source{{ID: "s", Provider: "codex"}})
	if err != nil || len(matches) != 1 {
		t.Fatalf("migration retry lost data: %+v %v", matches, err)
	}
}

func TestShortTermQueriesUseFTSAndMessageRowIDLookups(t *testing.T) {
	cache, source := shortSearchCorpus(t, 1000)
	raw, err := json.Marshal([]Source{source})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"龘", "龘靐", "龘靐 error_403", "龘 靐"} {
		statement, args := messageQuery(strings.Fields(query), string(raw))
		rows, err := cache.db.Query("EXPLAIN QUERY PLAN "+statement, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		explanation := strings.Join(plan, "\n")
		if !strings.Contains(explanation, "messages_short_fts VIRTUAL TABLE INDEX") || !strings.Contains(explanation, "SEARCH m USING INTEGER PRIMARY KEY") || strings.Contains(explanation, "SCAN m ") {
			t.Fatalf("%q scans messages instead of indexed row IDs:\n%s", query, explanation)
		}
		matches, _, err := cache.Query(context.Background(), query, []Source{source})
		if err != nil || len(matches) != 1 {
			t.Fatalf("%q: %+v %v", query, matches, err)
		}
	}
}

func shortSearchCorpus(t testing.TB, count int) (*Store, Source) {
	t.Helper()
	cache, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cache.Close() })
	source := Source{ID: "corpus", Provider: "codex"}
	job, _, err := cache.Begin(context.Background(), source, 1)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]Message, count)
	for i := range entries {
		entries[i] = Message{ID: fmt.Sprintf("message-%d", i), Kind: "assistant", Text: strings.Repeat("普通开发记录，检查代码与编译结果。", 8)}
	}
	entries[count/2].Text = "龘靐 ERROR_403 的处理记录"
	if err := cache.Page(context.Background(), source, job, entries, ""); err != nil {
		t.Fatal(err)
	}
	return cache, source
}

func BenchmarkShortTermSearch(b *testing.B) {
	for _, count := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("messages-%d", count), func(b *testing.B) {
			cache, source := shortSearchCorpus(b, count)
			for _, query := range []string{"龘", "龘靐"} {
				b.Run(query, func(b *testing.B) {
					for b.Loop() {
						matches, _, err := cache.Query(context.Background(), query, []Source{source})
						if err != nil || len(matches) != 1 {
							b.Fatalf("%q: %+v %v", query, matches, err)
						}
					}
				})
			}
		})
	}
}
