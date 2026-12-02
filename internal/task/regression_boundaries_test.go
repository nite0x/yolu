package task

import (
	"testing"
)

func TestRegressionWorktreePreparationCannotCreateResourcesForRunningTask(t *testing.T) {
	s, ctx := fixture(t)
	goal := createTask(t, s, ctx, "Execution owns its resources")
	if _, _, err := s.BeginRun(ctx, goal.ID, "active-execution", "execute"); err != nil {
		t.Fatal(err)
	}
	_, _, err := s.ReserveWorktreePreparation(ctx, WorktreePreparation{TaskID: goal.ID, ProjectID: "p", RequestID: "late-worktree", Fingerprint: "same-user-input", Path: "/tmp/task-worktree"})
	if err == nil {
		t.Fatal("running task admitted external Git work that cannot be linked until execution stops")
	}
}

func TestRegressionPendingPreparationBlocksRunBeforeConversationCreation(t *testing.T) {
	s, ctx := fixture(t)
	goal := createTask(t, s, ctx, "Finish resource preparation before execution")
	_, fresh, err := s.ReserveWorktreePreparation(ctx, WorktreePreparation{TaskID: goal.ID, ProjectID: "p", RequestID: "preparing-worktree", Fingerprint: "same-user-input", Path: "/tmp/task-worktree"})
	if err != nil || !fresh {
		t.Fatal("cannot reserve worktree preparation", err)
	}
	if _, _, err = s.BeginRun(ctx, goal.ID, "premature-execution", "execute"); err == nil {
		t.Fatal("agent execution raced an unfinished external resource preparation")
	}
	if err = s.FinishWorktreePreparation(ctx, goal.ID, "preparing-worktree", "prepared", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.BeginRun(ctx, goal.ID, "after-preparation", "execute"); err != nil {
		t.Fatal("finished preparation continued blocking the task", err)
	}
}

func TestRegressionChangedDeliveryPayloadCannotBypassUnresolvedRemoteWrite(t *testing.T) {
	s, ctx := fixture(t)
	goal, err := s.Create(ctx, CreateInput{Title: "Deliver once", IssueIDs: []string{"i"}, ProjectIDs: []string{"p"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Accept(ctx, goal.ID, true, "Reviewed manually"); err != nil {
		t.Fatal(err)
	}
	first, created, err := s.ReserveDelivery(ctx, goal.ID, "first-delivery", "i", "Initial summary", "")
	if err != nil || !created {
		t.Fatal("delivery reservation", err)
	}
	for _, status := range []string{"pending", "uncertain"} {
		if status != "pending" {
			if err = s.FinishDelivery(ctx, first.ID, status, "", "Response lost"); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err = s.ReserveDelivery(ctx, goal.ID, "new-"+status, "i", "Edited summary after "+status, ""); err == nil {
			t.Fatalf("new request/payload bypassed a %s remote write", status)
		}
	}
}
