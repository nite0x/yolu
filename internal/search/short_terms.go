package search

import (
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"

	"modernc.org/sqlite"
)

func init() {
	// A deterministic SQL function lets migration and all message-table triggers
	// use the same encoder, including writes through another pooled connection.
	sqlite.MustRegisterDeterministicScalarFunction("yolu_search_short_terms", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		body, ok := args[0].(string)
		if !ok {
			return nil, errors.New("search message body must be text")
		}
		return shortTokens(body), nil
	})
}

func shortToken(text string) string {
	// ASCII encoding makes punctuation, quotes and FTS operators literal tokens.
	return "x" + hex.EncodeToString([]byte(text))
}

func shortTokens(body string) string {
	seen := make(map[string]bool)
	var terms []string
	add := func(text string) {
		if !seen[text] {
			seen[text] = true
			terms = append(terms, shortToken(text))
		}
	}
	previous := ""
	for _, char := range strings.ToLower(body) {
		if unicode.IsSpace(char) {
			previous = ""
			continue
		}
		current := string(char)
		add(current)
		if previous != "" {
			add(previous + current)
		}
		previous = current
	}
	return strings.Join(terms, " ")
}

func (s *Store) migrate() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		_, err = tx.Exec(`
CREATE VIRTUAL TABLE messages_short_fts USING fts5(terms,content='',contentless_delete=1,detail=none,tokenize='ascii');
DROP TRIGGER messages_insert;
DROP TRIGGER messages_delete;
DROP TRIGGER messages_update;
CREATE TRIGGER messages_insert AFTER INSERT ON messages BEGIN
 INSERT INTO messages_fts(rowid,body) VALUES(new.rowid,new.body);
 INSERT INTO messages_short_fts(rowid,terms) VALUES(new.rowid,yolu_search_short_terms(new.body));
END;
CREATE TRIGGER messages_delete AFTER DELETE ON messages BEGIN
 INSERT INTO messages_fts(messages_fts,rowid,body) VALUES('delete',old.rowid,old.body);
 DELETE FROM messages_short_fts WHERE rowid=old.rowid;
END;
CREATE TRIGGER messages_update AFTER UPDATE ON messages BEGIN
 INSERT INTO messages_fts(messages_fts,rowid,body) VALUES('delete',old.rowid,old.body);
 INSERT INTO messages_fts(rowid,body) VALUES(new.rowid,new.body);
 DELETE FROM messages_short_fts WHERE rowid=old.rowid;
 INSERT INTO messages_short_fts(rowid,terms) VALUES(new.rowid,yolu_search_short_terms(new.body));
END;
INSERT INTO messages_short_fts(rowid,terms) SELECT rowid,yolu_search_short_terms(body) FROM messages;
PRAGMA user_version=1;`)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
