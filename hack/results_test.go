//go:build unix

package hack

import (
	"bytes"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Every tracked run directory under results/ has a row in results/README.md, so no run
// lands without saying what it is and whether it counts.
func TestResultsIndex(t *testing.T) {
	out, err := exec.Command("git", "-C", "..", "ls-files", "results").Output()
	if err != nil {
		t.Skip("needs a git checkout:", err)
	}
	index, err := os.ReadFile("../results/README.md")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, f := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if parts := strings.SplitN(f, "/", 3); len(parts) == 3 && !slices.Contains(dirs, parts[1]) {
			dirs = append(dirs, parts[1])
		}
	}
	for _, d := range dirs {
		if !bytes.Contains(index, []byte("| [`"+d+"`]("+d+"/")) {
			t.Errorf("results/README.md has no row for %s; add one that starts | [`%s`](%s/", d, d, d)
		}
	}
	if len(dirs) == 0 {
		t.Fatal("git ls-files lists no run directory under results/")
	}
}
