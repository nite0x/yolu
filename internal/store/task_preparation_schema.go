package store

import "database/sql"

// MigrateTaskPreparations stores intent before Git creates a directory. SQLite
// cannot roll back Git, so an interrupted receipt is kept for user inspection.
func MigrateTaskPreparations(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE TABLE IF NOT EXISTS task_worktree_preparations (
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
 fingerprint TEXT NOT NULL,
 path TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('starting','prepared','uncertain')),
 error TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 PRIMARY KEY(task_id,request_id));
CREATE INDEX IF NOT EXISTS task_preparations_status ON task_worktree_preparations(status);`)
	if err != nil {
		return err
	}
	return MigrateTaskPlanning(tx)
}
