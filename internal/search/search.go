// Package search owns the rebuildable conversation text cache and FTS index.
package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type Store struct{ db *sql.DB }

type Source struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Owner    string `json:"owner"`
}

type Message struct {
	TurnID string `json:"turn_id"`
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
}

type Match struct {
	Source  `json:"source"`
	Message `json:"message"`
	Snippet string `json:"snippet"`
}

type Progress struct {
	Indexed int `json:"indexed"`
	Total   int `json:"total"`
	Failed  int `json:"failed"`
}

type Job struct {
	Generation string
	Cursor     string
}

func Open(directory string) (*Store, error) {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(directory, "conversation-search.db"))}
	db, err := sql.Open("sqlite", u.String()+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if err := store.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

const schema = `
CREATE TABLE IF NOT EXISTS sources (
 session_id TEXT NOT NULL, provider TEXT NOT NULL, owner TEXT NOT NULL,
 active TEXT NOT NULL DEFAULT '', generation TEXT NOT NULL DEFAULT '',
 version INTEGER NOT NULL DEFAULT -1, indexed_version INTEGER NOT NULL DEFAULT -1,
 cursor TEXT NOT NULL DEFAULT '', indexed_at INTEGER NOT NULL DEFAULT 0,
 retry_at INTEGER NOT NULL DEFAULT 0, failed INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(session_id,provider,owner));
CREATE TABLE IF NOT EXISTS messages (
 rowid INTEGER PRIMARY KEY, session_id TEXT NOT NULL, provider TEXT NOT NULL, owner TEXT NOT NULL,
 generation TEXT NOT NULL, turn_id TEXT NOT NULL, message_id TEXT NOT NULL, kind TEXT NOT NULL, body TEXT NOT NULL,
 UNIQUE(session_id,provider,owner,generation,turn_id,message_id),
 FOREIGN KEY(session_id,provider,owner) REFERENCES sources(session_id,provider,owner) ON DELETE CASCADE);
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(body,content=messages,content_rowid=rowid,tokenize='trigram');
CREATE TRIGGER IF NOT EXISTS messages_insert AFTER INSERT ON messages BEGIN
 INSERT INTO messages_fts(rowid,body) VALUES(new.rowid,new.body);
END;
CREATE TRIGGER IF NOT EXISTS messages_delete AFTER DELETE ON messages BEGIN
 INSERT INTO messages_fts(messages_fts,rowid,body) VALUES('delete',old.rowid,old.body);
END;
CREATE TRIGGER IF NOT EXISTS messages_update AFTER UPDATE ON messages BEGIN
 INSERT INTO messages_fts(messages_fts,rowid,body) VALUES('delete',old.rowid,old.body);
 INSERT INTO messages_fts(rowid,body) VALUES(new.rowid,new.body);
END;`

func (s *Store) Close() error { return s.db.Close() }

// Begin resumes a partially indexed version. The active snapshot stays searchable
// until all pages of its replacement have been read successfully.
func (s *Store) Begin(ctx context.Context, source Source, version int64) (Job, bool, error) {
	var job Job
	var savedVersion, indexedVersion, indexedAt, retryAt int64
	err := s.db.QueryRowContext(ctx, `SELECT generation,cursor,version,indexed_version,indexed_at,retry_at FROM sources WHERE session_id=? AND provider=? AND owner=?`, source.ID, source.Provider, source.Owner).
		Scan(&job.Generation, &job.Cursor, &savedVersion, &indexedVersion, &indexedAt, &retryAt)
	if err != nil && err != sql.ErrNoRows {
		return job, false, err
	}
	if err == nil && (retryAt > time.Now().Unix() || job.Generation == "" && indexedVersion == version && time.Now().Unix()-indexedAt < 600) {
		return job, false, nil
	}
	if job.Generation != "" && savedVersion == version {
		return job, true, nil
	}
	job = Job{Generation: fmt.Sprintf("%d", time.Now().UnixNano())}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return job, false, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO sources(session_id,provider,owner,generation,version) VALUES(?,?,?,?,?)
ON CONFLICT(session_id,provider,owner) DO UPDATE SET generation=excluded.generation,version=excluded.version,cursor='',failed=0,retry_at=0`, source.ID, source.Provider, source.Owner, job.Generation, version)
	if err == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE session_id=? AND provider=? AND owner=? AND generation<>(SELECT active FROM sources WHERE session_id=? AND provider=? AND owner=?)`, source.ID, source.Provider, source.Owner, source.ID, source.Provider, source.Owner)
	}
	if err != nil {
		return job, false, err
	}
	return job, true, tx.Commit()
}

// Page commits both messages and the next cursor, making retries idempotent.
func (s *Store) Page(ctx context.Context, source Source, job Job, entries []Message, next string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, entry := range entries {
		if entry.Kind != "user" && entry.Kind != "assistant" || strings.TrimSpace(entry.Text) == "" {
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO messages(session_id,provider,owner,generation,turn_id,message_id,kind,body) VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(session_id,provider,owner,generation,turn_id,message_id) DO UPDATE SET kind=excluded.kind,body=excluded.body`, source.ID, source.Provider, source.Owner, job.Generation, entry.TurnID, entry.ID, entry.Kind, entry.Text)
		if err != nil {
			return err
		}
	}
	if next != "" {
		_, err = tx.ExecContext(ctx, `UPDATE sources SET cursor=?,failed=0,retry_at=0 WHERE session_id=? AND provider=? AND owner=? AND generation=?`, next, source.ID, source.Provider, source.Owner, job.Generation)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE sources SET active=generation,generation='',cursor='',indexed_version=version,indexed_at=?,failed=0,retry_at=0 WHERE session_id=? AND provider=? AND owner=? AND generation=?`, time.Now().Unix(), source.ID, source.Provider, source.Owner, job.Generation)
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE session_id=? AND provider=? AND owner=? AND generation<>?`, source.ID, source.Provider, source.Owner, job.Generation)
		}
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Fail(ctx context.Context, source Source) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sources SET failed=1,retry_at=? WHERE session_id=? AND provider=? AND owner=?`, time.Now().Add(time.Minute).Unix(), source.ID, source.Provider, source.Owner)
	return err
}

func (s *Store) Invalidate(ctx context.Context, source Source) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sources SET indexed_at=0,indexed_version=-1,retry_at=0,generation='',cursor='' WHERE session_id=? AND provider=? AND owner=?`, source.ID, source.Provider, source.Owner)
	return err
}

func (s *Store) Retry(ctx context.Context, sources []Source) error {
	raw, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE sources SET retry_at=0 WHERE EXISTS (SELECT 1 FROM json_each(?) a WHERE json_extract(a.value,'$.id')=sources.session_id AND json_extract(a.value,'$.provider')=sources.provider AND json_extract(a.value,'$.owner')=sources.owner)`, string(raw))
	return err
}

// RemoveMissing uses the complete metadata inventory, including other cloud
// accounts, so logout never deletes their cache. Query visibility is separate.
func (s *Store) RemoveMissing(ctx context.Context, sources []Source) error {
	raw, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM sources WHERE NOT EXISTS (SELECT 1 FROM json_each(?) a WHERE json_extract(a.value,'$.id')=sources.session_id AND json_extract(a.value,'$.provider')=sources.provider AND json_extract(a.value,'$.owner')=sources.owner)`, string(raw))
	return err
}

const visibleSources = ` JOIN json_each(?) a ON json_extract(a.value,'$.id')=s.session_id AND json_extract(a.value,'$.provider')=s.provider AND json_extract(a.value,'$.owner')=s.owner `

func (s *Store) Query(ctx context.Context, query string, sources []Source) ([]Match, Progress, error) {
	result := []Match{}
	progress := Progress{Total: len(sources)}
	raw, err := json.Marshal(sources)
	if err != nil {
		return result, progress, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(sum(s.active<>''),0),COALESCE(sum(s.failed),0) FROM sources s`+visibleSources, string(raw)).Scan(&progress.Indexed, &progress.Failed)
	if err != nil || strings.TrimSpace(query) == "" {
		return result, progress, err
	}
	terms := strings.Fields(strings.ToLower(query))
	statement, args := messageQuery(terms, string(raw))
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return result, progress, err
	}
	defer rows.Close()
	for rows.Next() {
		var match Match
		if err := rows.Scan(&match.Source.ID, &match.Provider, &match.Owner, &match.TurnID, &match.Message.ID, &match.Kind, &match.Text); err != nil {
			return result, progress, err
		}
		match.Snippet = excerpt(match.Text, terms[0])
		match.Text = "" // HTTP callers expose bounded previews, never whole cached messages.
		result = append(result, match)
	}
	return result, progress, rows.Err()
}

func messageQuery(terms []string, sourcesJSON string) (string, []any) {
	var fulltext []string
	var shortTerms []string
	var conditions []string
	var literalArgs []any
	for _, term := range terms {
		if utf8.RuneCountInString(term) >= 3 {
			fulltext = append(fulltext, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
			conditions = append(conditions, `instr(lower(m.body),?)>0`)
			literalArgs = append(literalArgs, term)
		} else {
			shortTerms = append(shortTerms, shortToken(term))
		}
	}
	var candidates []string
	var args []any
	if len(shortTerms) > 0 {
		candidates = append(candidates, `SELECT rowid FROM messages_short_fts WHERE messages_short_fts MATCH ?`)
		args = append(args, strings.Join(shortTerms, " AND "))
	}
	if len(fulltext) > 0 {
		candidates = append(candidates, `SELECT rowid FROM messages_fts WHERE messages_fts MATCH ?`)
		args = append(args, strings.Join(fulltext, " AND "))
	}
	args = append(args, sourcesJSON)
	args = append(args, literalArgs...)
	where := ""
	if len(conditions) > 0 {
		where = ` WHERE ` + strings.Join(conditions, " AND ")
	}
	// Materialize indexed candidates and keep the message lookup after them.
	// Otherwise SQLite can walk every message in each authorized conversation.
	return `WITH candidates AS MATERIALIZED (` + strings.Join(candidates, ` INTERSECT `) + `)
SELECT m.session_id,m.provider,m.owner,m.turn_id,m.message_id,m.kind,m.body
FROM candidates c CROSS JOIN messages m ON m.rowid=c.rowid
JOIN sources s ON m.session_id=s.session_id AND m.provider=s.provider AND m.owner=s.owner AND m.generation=s.active` + visibleSources + where + ` ORDER BY s.indexed_version DESC,m.rowid DESC LIMIT 50`, args
}

func excerpt(body, term string) string {
	lower := strings.ToLower(body)
	position := strings.Index(lower, term)
	start := 0
	if position > 0 {
		start = max(0, utf8.RuneCountInString(lower[:position])-45)
	}
	runes := []rune(body)
	end := min(len(runes), start+180)
	preview := string(runes[start:end])
	if start > 0 {
		preview = "…" + preview
	}
	if end < len(runes) {
		preview += "…"
	}
	return preview
}
