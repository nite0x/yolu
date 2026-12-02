package store

import "database/sql"

// MigrateTasks adds task-owned relationships without changing the lifetime of
// projects, Git worktrees, conversations or external issues.
func MigrateTasks(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS tasks (
 id TEXT PRIMARY KEY, parent_id TEXT REFERENCES tasks(id) ON DELETE RESTRICT,
 title TEXT NOT NULL, objective TEXT NOT NULL, acceptance_criteria TEXT NOT NULL DEFAULT '[]',
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','running','waiting','completed','failed','canceled')),
 stage TEXT NOT NULL DEFAULT 'planning' CHECK(stage IN ('planning','preparing','executing','verifying','delivering')),
 archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)), revision INTEGER NOT NULL DEFAULT 1,
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL, completed_at TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS tasks_parent ON tasks(parent_id,created_at,id);
CREATE INDEX IF NOT EXISTS tasks_state ON tasks(archived,status,updated_at);
CREATE TABLE IF NOT EXISTS task_create_requests (
 request_id TEXT PRIMARY KEY, fingerprint TEXT NOT NULL, task_id TEXT NOT NULL REFERENCES tasks(id));
CREATE TABLE IF NOT EXISTS task_plans (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 version INTEGER NOT NULL, text TEXT NOT NULL, subtasks TEXT NOT NULL DEFAULT '[]', confirmed INTEGER NOT NULL CHECK(confirmed IN (0,1)),
 created_at TEXT NOT NULL, UNIQUE(task_id,version));
CREATE TABLE IF NOT EXISTS task_dependencies (
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 depends_on TEXT NOT NULL REFERENCES tasks(id) ON DELETE RESTRICT,
 created_at TEXT NOT NULL, PRIMARY KEY(task_id,depends_on), CHECK(task_id<>depends_on));
CREATE INDEX IF NOT EXISTS task_dependency_reverse ON task_dependencies(depends_on);
CREATE TABLE IF NOT EXISTS task_issue_links (
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE RESTRICT,
 created_at TEXT NOT NULL, PRIMARY KEY(task_id,issue_id));
CREATE TABLE IF NOT EXISTS task_issue_snapshots (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE RESTRICT,
 identifier TEXT NOT NULL, title TEXT NOT NULL, description TEXT NOT NULL,
 source_updated_at TEXT NOT NULL, content_hash TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS task_snapshot_latest ON task_issue_snapshots(task_id,issue_id,created_at);
CREATE TABLE IF NOT EXISTS task_project_links (
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 created_at TEXT NOT NULL, PRIMARY KEY(task_id,project_id));
CREATE TABLE IF NOT EXISTS task_worktree_links (
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 path TEXT NOT NULL, mode TEXT NOT NULL CHECK(mode IN ('existing','dedicated','shared')),
 created_at TEXT NOT NULL, PRIMARY KEY(task_id,path));
CREATE TABLE IF NOT EXISTS task_agent_assignments (
 task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
 provider TEXT NOT NULL, profile TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
 permission TEXT NOT NULL DEFAULT 'ask', worktree_path TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS task_conversation_links (
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 conversation_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 created_at TEXT NOT NULL, PRIMARY KEY(task_id,conversation_id));
CREATE INDEX IF NOT EXISTS task_conversation_reverse ON task_conversation_links(conversation_id,task_id);
CREATE TABLE IF NOT EXISTS task_runs (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE RESTRICT,
 request_id TEXT NOT NULL UNIQUE, fingerprint TEXT NOT NULL, purpose TEXT NOT NULL,
 conversation_id TEXT,
 provider TEXT NOT NULL, cwd TEXT NOT NULL, context_hash TEXT NOT NULL,
 context_json TEXT NOT NULL, requirements TEXT NOT NULL DEFAULT '[]',
 status TEXT NOT NULL CHECK(status IN ('reserved','starting','running','succeeded','failed','interrupted','canceled','uncertain')),
 turn_id TEXT NOT NULL DEFAULT '', runtime_status TEXT NOT NULL DEFAULT '',
 error TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, ended_at TEXT NOT NULL DEFAULT '');
CREATE UNIQUE INDEX IF NOT EXISTS task_active_run ON task_runs(task_id)
 WHERE status IN ('reserved','starting','running');
CREATE INDEX IF NOT EXISTS task_run_conversation ON task_runs(conversation_id,started_at);
CREATE TABLE IF NOT EXISTS task_artifacts (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 run_id TEXT REFERENCES task_runs(id) ON DELETE RESTRICT,
 kind TEXT NOT NULL, title TEXT NOT NULL, uri TEXT NOT NULL, summary TEXT NOT NULL,
 verified INTEGER NOT NULL DEFAULT 0 CHECK(verified IN (0,1)), created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS task_artifact_task ON task_artifacts(task_id,created_at);
CREATE TABLE IF NOT EXISTS task_memory_refs (
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 memory_id TEXT NOT NULL, title TEXT NOT NULL, PRIMARY KEY(task_id,memory_id));
CREATE TABLE IF NOT EXISTS task_acceptance_results (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 accepted INTEGER NOT NULL CHECK(accepted IN (0,1)), summary TEXT NOT NULL,
 criteria TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS task_events (
 id INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 kind TEXT NOT NULL, message TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS task_event_task ON task_events(task_id,id);
CREATE TABLE IF NOT EXISTS task_deliveries (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE RESTRICT,
 issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE RESTRICT,
 request_id TEXT NOT NULL UNIQUE, fingerprint TEXT NOT NULL,
 comment TEXT NOT NULL, transition TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL CHECK(status IN ('pending','sending','succeeded','failed','uncertain')),
 comment_id TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS task_delivery_task ON task_deliveries(task_id,created_at);
CREATE UNIQUE INDEX IF NOT EXISTS task_delivery_payload ON task_deliveries(fingerprint);
`)
	if err != nil {
		return err
	}
	for _, item := range []struct{ table, name, definition string }{{"task_runs", "turn_id", "TEXT NOT NULL DEFAULT ''"}, {"task_runs", "runtime_status", "TEXT NOT NULL DEFAULT ''"}, {"task_plans", "subtasks", "TEXT NOT NULL DEFAULT '[]'"}} {
		columns, err := tableColumns(tx, item.table)
		if err != nil {
			return err
		}
		if !columns[item.name] {
			if _, err = tx.Exec("ALTER TABLE " + item.table + " ADD COLUMN " + item.name + " " + item.definition); err != nil {
				return err
			}
		}
	}
	return MigrateTaskPreparations(tx)
}
