package store

import "database/sql"

func MigrateTaskPlanning(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE TABLE IF NOT EXISTS task_plan_proposals (
 run_id TEXT PRIMARY KEY REFERENCES task_runs(id) ON DELETE CASCADE,
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 payload TEXT NOT NULL,
 created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS task_plan_proposals_task ON task_plan_proposals(task_id,created_at);`)
	return err
}
