package mcpserver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImportOnlyFromAllowedDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BUDGETCTL_MCP_DIRS", "")
	for rel, ok := range map[string]bool{"Downloads/a.csv": true, "secret.csv": false, "Downloads/.x/a.csv": false} {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("a"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := checkImportFile(p) == nil; got != ok {
			t.Errorf("%s: allowed=%v", rel, got)
		}
	}
}
