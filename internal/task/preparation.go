package task

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type WorktreePreparation struct {
	TaskID      string `json:"task_id"`
	RequestID   string `json:"request_id"`
	ProjectID   string `json:"project_id"`
	Fingerprint string `json:"-"`
	Path        string `json:"path"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
}

func (s *Service) WorktreePreparation(ctx context.Context, taskID, requestID string) (WorktreePreparation, error) {
	var p WorktreePreparation
	err := s.Store.DB.QueryRowContext(ctx, `SELECT task_id,request_id,COALESCE(project_id,''),fingerprint,path,status,error FROM task_worktree_preparations WHERE task_id=? AND request_id=?`, taskID, requestID).Scan(&p.TaskID, &p.RequestID, &p.ProjectID, &p.Fingerprint, &p.Path, &p.Status, &p.Error)
	return p, err
}

// ReserveWorktreePreparation commits an idempotency receipt before touching Git.
// An uncertain receipt deliberately cannot be retried automatically.
func (s *Service) ReserveWorktreePreparation(ctx context.Context, in WorktreePreparation) (WorktreePreparation, bool, error) {
	if in.TaskID == "" || strings.TrimSpace(in.RequestID) == "" || len(in.RequestID) > 100 || in.ProjectID == "" || in.Fingerprint == "" || in.Path == "" {
		return WorktreePreparation{}, false, invalid("provide task, project, path and a worktree request ID")
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return WorktreePreparation{}, false, err
	}
	defer tx.Rollback()
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id=? AND archived=0`, in.TaskID).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return WorktreePreparation{}, false, missing("task")
		}
		return WorktreePreparation{}, false, err
	}
	if status == "running" || status == "completed" || status == "canceled" {
		return WorktreePreparation{}, false, conflict("reopen the task before preparing another worktree")
	}
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_runs WHERE task_id=? AND status IN('reserved','starting','running','uncertain')`, in.TaskID).Scan(&active); err != nil {
		return WorktreePreparation{}, false, err
	}
	if active > 0 {
		return WorktreePreparation{}, false, conflict("inspect or finish the active execution before preparing another worktree")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `INSERT INTO task_worktree_preparations(task_id,request_id,project_id,fingerprint,path,status,created_at,updated_at) VALUES(?,?,?,?,?,'starting',?,?) ON CONFLICT(task_id,request_id) DO NOTHING`, in.TaskID, in.RequestID, in.ProjectID, in.Fingerprint, in.Path, now, now)
	if err != nil {
		return WorktreePreparation{}, false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return WorktreePreparation{}, false, err
	}
	var stored WorktreePreparation
	err = tx.QueryRowContext(ctx, `SELECT task_id,request_id,COALESCE(project_id,''),fingerprint,path,status,error FROM task_worktree_preparations WHERE task_id=? AND request_id=?`, in.TaskID, in.RequestID).Scan(&stored.TaskID, &stored.RequestID, &stored.ProjectID, &stored.Fingerprint, &stored.Path, &stored.Status, &stored.Error)
	if err != nil {
		return WorktreePreparation{}, false, err
	}
	if stored.Fingerprint != in.Fingerprint {
		return WorktreePreparation{}, false, conflict("worktree request ID was already used with different input")
	}
	if err := tx.Commit(); err != nil {
		return WorktreePreparation{}, false, err
	}
	return stored, count == 1, nil
}

func (s *Service) FinishWorktreePreparation(ctx context.Context, taskID, requestID, status, message string) error {
	if status != "prepared" && status != "uncertain" {
		return invalid("invalid worktree preparation outcome")
	}
	_, err := s.Store.DB.ExecContext(ctx, `UPDATE task_worktree_preparations SET status=?,error=?,updated_at=? WHERE task_id=? AND request_id=? AND status='starting'`, status, message, time.Now().UTC().Format(time.RFC3339Nano), taskID, requestID)
	return err
}

func (s *Service) RecoverWorktreePreparations(ctx context.Context) error {
	_, err := s.Store.DB.ExecContext(ctx, `UPDATE task_worktree_preparations SET status='uncertain',error='Application stopped during Git worktree preparation. Inspect the project worktrees before retrying.',updated_at=? WHERE status='starting'`, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
