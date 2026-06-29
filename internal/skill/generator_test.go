package skill

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateDefaultsToAllAgents(t *testing.T) {
	dir := t.TempDir()
	results, err := Generate(Options{Scope: ScopeProject, Project: dir, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != len(supportedAgents) {
		t.Fatalf("results len = %d", len(results))
	}
	for _, result := range results {
		if !result.Written {
			t.Fatalf("%s was not written", result.Agent)
		}
		if _, err := os.Stat(result.Path); err != nil {
			t.Fatalf("%s: %v", result.Path, err)
		}
	}
}

func TestResolveProjectPaths(t *testing.T) {
	dir := t.TempDir()
	path, err := ResolvePath("codex", ScopeProject, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, ".codex", "skills", "awsctx", "SKILL.md")
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
}
