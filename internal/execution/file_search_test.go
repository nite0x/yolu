package execution

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSearchWorkspaceFilesBoundariesAndRemote(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"src", ".git"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"src/权限.ts", "src/auth.ts", ".git/secret.ts"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte("preview"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.ts"), []byte("outside"), 0600)
	os.Symlink(outside, filepath.Join(root, "linked"))
	os.Symlink(filepath.Join(outside, "secret.ts"), filepath.Join(root, "escape.ts"))
	for _, ctx := range []context.Context{context.Background(), WithClient(context.Background(), streamTestClient(t))} {
		for _, query := range []string{"权限", "src/权限.ts", "SRC/AUTH"} {
			result, err := SearchWorkspaceFiles(ctx, root, query, 10)
			if err != nil || len(result.Entries) != 1 {
				t.Fatalf("%q: %+v %v", query, result, err)
			}
		}
		for _, query := range []string{"secret", "escape", "../", ".git"} {
			result, err := SearchWorkspaceFiles(ctx, root, query, 10)
			if err != nil || len(result.Entries) != 0 {
				t.Fatalf("boundary %q: %+v %v", query, result, err)
			}
		}
		result, err := SearchWorkspaceFiles(ctx, root, ".ts", 1)
		if err != nil || len(result.Entries) != 1 || !result.Truncated {
			t.Fatalf("limit %+v %v", result, err)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := SearchWorkspaceFiles(cancelled, root, ".ts", 10); err == nil {
			t.Fatal("cancelled search completed")
		}
	}
}
