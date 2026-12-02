package agentprompt

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestInspectionFreezesTextAndExcludesCredentialsAndImages(t *testing.T) {
	var inspector Inspector
	plan := Conversation(User{Enabled: true, Text: "user text", Revision: 3}, false)
	params := map[string]any{"developerInstructions": plan.Text(), "input": []any{map[string]any{"type": "text", "text": "task input"}, map[string]any{"type": "image", "url": "IMAGE_SECRET"}}, "config": map[string]any{"features.apps": false, "mcp_servers": map[string]any{"private": map[string]any{"env": map[string]string{"TOKEN": "TOKEN_SECRET"}}}}}
	id := inspector.Begin("thread", "conversation", "thread/start", params, plan)
	params["developerInstructions"] = "changed"
	inspector.Finish(id, "thread", nil)
	entries := inspector.List("thread")
	raw, _ := json.Marshal(entries)
	if len(entries) != 1 || entries[0].Status != "accepted" || entries[0].Input != "task input" || !strings.Contains(string(raw), "user text") || strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "changed") {
		t.Fatal(string(raw))
	}
	entries[0].Fragments[0].Text = "mutated viewer"
	if inspector.List("thread")[0].Fragments[0].Text != "user text" {
		t.Fatal("inspection shares mutable slices")
	}
	id = inspector.Begin("thread", "conversation", "turn/start", nil, plan)
	inspector.Finish(id, "thread", context.DeadlineExceeded)
	if inspector.List("thread")[0].Status != "uncertain" {
		t.Fatal("timeout claimed a definite outcome")
	}
}

func TestConversationDoesNotInventUserInstructions(t *testing.T) {
	for _, user := range []User{{}, {Text: "disabled"}, {Enabled: true, Text: " \n "}} {
		for _, fragment := range Conversation(user, false).Fragments {
			if fragment.Owner == "user" {
				t.Fatal("default user instructions were generated")
			}
		}
	}
}
