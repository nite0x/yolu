package store

import "database/sql"

// MigrateIssues participates in the store's existing atomic migration transaction.
func MigrateIssues(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS issue_source_connections (
 id TEXT PRIMARY KEY, provider_id TEXT NOT NULL, name TEXT NOT NULL,
 credential_ref TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1,
 allow_write INTEGER NOT NULL DEFAULT 0, sync_interval_seconds INTEGER NOT NULL DEFAULT 300,
 config TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, removed_at TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS issue_source_scopes (
 id TEXT PRIMARY KEY, connection_id TEXT NOT NULL REFERENCES issue_source_connections(id) ON DELETE CASCADE,
 external_id TEXT NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1,
 UNIQUE(connection_id,kind,external_id));
CREATE TABLE IF NOT EXISTS issue_sync_states (
 scope_id TEXT PRIMARY KEY REFERENCES issue_source_scopes(id) ON DELETE CASCADE,
 connection_id TEXT NOT NULL REFERENCES issue_source_connections(id) ON DELETE CASCADE,
 status TEXT NOT NULL DEFAULT 'idle', cursor TEXT NOT NULL DEFAULT '', since TEXT NOT NULL DEFAULT '',
 window_started_at TEXT NOT NULL DEFAULT '', last_synced_at TEXT NOT NULL DEFAULT '', last_full_sync_at TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', next_retry_at TEXT NOT NULL DEFAULT '', failure_count INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS issues (
 id TEXT PRIMARY KEY, connection_id TEXT NOT NULL REFERENCES issue_source_connections(id) ON DELETE RESTRICT,
 external_id TEXT NOT NULL, identifier TEXT NOT NULL, title TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
 url TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, remote_status TEXT NOT NULL, priority INTEGER,
 assignees TEXT NOT NULL DEFAULT '[]', labels TEXT NOT NULL DEFAULT '[]', metadata TEXT NOT NULL DEFAULT '{}',
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL, synced_at TEXT NOT NULL, available INTEGER NOT NULL DEFAULT 1,
 UNIQUE(connection_id,external_id));
CREATE TABLE IF NOT EXISTS issue_scope_links (
 issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
 scope_id TEXT NOT NULL REFERENCES issue_source_scopes(id) ON DELETE CASCADE,
 last_seen_at TEXT NOT NULL DEFAULT '', active INTEGER NOT NULL DEFAULT 1,
 PRIMARY KEY(issue_id,scope_id));
CREATE TABLE IF NOT EXISTS issue_comments (
 issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE, external_id TEXT NOT NULL,
 body TEXT NOT NULL, author TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, url TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(issue_id,external_id));
CREATE INDEX IF NOT EXISTS idx_issues_status_updated ON issues(status,updated_at DESC,id);
CREATE INDEX IF NOT EXISTS idx_issues_connection ON issues(connection_id,updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_issue_scope_issue ON issue_scope_links(scope_id,issue_id);
CREATE INDEX IF NOT EXISTS idx_issue_sync_connection ON issue_sync_states(connection_id);
`)
	if err != nil {
		return err
	}
	columns, err := tableColumns(tx, "issue_scope_links")
	if err != nil {
		return err
	}
	if !columns["last_seen_at"] {
		if _, err = tx.Exec("ALTER TABLE issue_scope_links ADD COLUMN last_seen_at TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if !columns["active"] {
		if _, err = tx.Exec("ALTER TABLE issue_scope_links ADD COLUMN active INTEGER NOT NULL DEFAULT 1"); err != nil {
			return err
		}
	}

	syncColumns, err := tableColumns(tx, "issue_sync_states")
	if err != nil {
		return err
	}
	if !syncColumns["next_retry_at"] {
		if _, err = tx.Exec("ALTER TABLE issue_sync_states ADD COLUMN next_retry_at TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if !syncColumns["failure_count"] {
		if _, err = tx.Exec("ALTER TABLE issue_sync_states ADD COLUMN failure_count INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	connectionColumns, err := tableColumns(tx, "issue_source_connections")
	if err != nil {
		return err
	}
	if !connectionColumns["removed_at"] {
		if _, err = tx.Exec("ALTER TABLE issue_source_connections ADD COLUMN removed_at TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	return nil
}
