package task

import (
	"context"
	"encoding/json"
	"strings"
)

// ValidatePlanProposal checks agent output without granting it execution or
// acceptance authority. The user still confirms a separate PlanInput.
func ValidatePlanProposal(in PlanInput) error {
	if err := ValidatePlanInput(in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Text) == "" || len(in.Text) > 64000 || len(in.Subtasks) > 30 {
		return invalid("Planning proposal must contain a plan and at most 30 subtasks")
	}
	for _, subtask := range in.Subtasks {
		if strings.TrimSpace(subtask.Objective) == "" {
			return invalid("Each proposed subtask needs an objective")
		}
	}
	return nil
}

func (s *Service) StorePlanProposal(ctx context.Context, taskID, runID string, in PlanInput) error {
	if err := ValidatePlanProposal(in); err != nil {
		return err
	}
	run, err := s.Run(ctx, runID)
	if err != nil {
		return err
	}
	if run.TaskID != taskID || run.Purpose != "plan" || run.Status != "succeeded" {
		return conflict("Planning proposals require a successful planning execution for the same task")
	}
	in.Confirmed = false
	payload, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = s.Store.DB.ExecContext(ctx, `INSERT INTO task_plan_proposals(run_id,task_id,payload,created_at) VALUES(?,?,?,?) ON CONFLICT(run_id) DO NOTHING`, runID, taskID, string(payload), now())
	return err
}

func (s *Service) PlanProposal(ctx context.Context, taskID string) (PlanInput, string, error) {
	var payload, runID string
	err := s.Store.DB.QueryRowContext(ctx, `SELECT payload,run_id FROM task_plan_proposals WHERE task_id=? ORDER BY created_at DESC,run_id LIMIT 1`, taskID).Scan(&payload, &runID)
	var in PlanInput
	if err == nil {
		err = json.Unmarshal([]byte(payload), &in)
	}
	return in, runID, err
}
