//go:build unix

package hack

import (
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The tests are adapted from agentbox's hack/docs_lint_test.go (github.com/dbabi/agentbox, Apache-2.0).

// runDocsLint runs docs-lint.sh on the given files, under dash when it is installed, as CI's
// /bin/sh is, and returns its findings, one "file:line: rule" each.
func runDocsLint(t *testing.T, files ...string) []string {
	t.Helper()
	sh, err := exec.LookPath("dash")
	if err != nil {
		sh = "sh"
	}
	out, err := exec.Command(sh, append([]string{"docs-lint.sh"}, files...)...).Output()
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		t.Fatal(err)
	}
	if (err == nil) != (len(out) == 0) {
		t.Fatalf("exit status %v does not match the findings:\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if lines[0] == "" {
		return nil
	}
	return lines
}

func writeLines(t *testing.T, path string, lines []string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Each rule fires on its bad line, and only there.
func TestDocsLintRules(t *testing.T) {
	dir := t.TempDir()
	writeLines(t, filepath.Join(dir, "exists.md"), nil)
	bad := []struct{ rule, line string }{
		{"plan-version", "This follows design v5.3."},
		{"staffing", "Two engineers build it."},
		{"author-path", "Run it from /" + "Users/someone/src."},
		{"private-key", "-----BEGIN " + "OPENSSH PRIVATE KEY-----"},
		{"search-domains", `{"msg":"Using search domains: [corp.example.com example.com]"}`},
		{"broken-link missing.md", "Read [the guide](missing.md)."},
		{"broken-link missing.png", `<img src="missing.png" alt="">`},
		{"broken-link missing-ref.md", "[ref]: missing-ref.md"},
	}
	good := []string{
		"# A page",
		"Read [the guide](exists.md#a-heading), [the site](https://example.com) and [the top](#a-page).",
		`<img src="exists.md" alt="">`,
		`{"msg":"Using search domains: <redacted>"} {"msg":"Using search domains: []"}`,
		"The VM keeps its state in /var/lib/sandbox-bench.",
		"```sh",
		"[nothing](missing-in-code.md)",
		"```",
		"[ref]: exists.md",
	}
	page := filepath.Join(dir, "page.md")
	var text, want []string
	for i, b := range bad {
		text = append(text, b.line)
		want = append(want, page+":"+strconv.Itoa(i+1)+": "+b.rule)
	}
	writeLines(t, page, append(text, good...))
	if got := runDocsLint(t, page); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A file under results/ gets only the private rules, also inside a .gz file, and no link check.
func TestDocsLintResults(t *testing.T) {
	run := filepath.Join(t.TempDir(), "results", "run")
	txt := filepath.Join(run, "commands.txt")
	writeLines(t, txt, []string{
		"# design v5.3, two engineers, [a link](missing.md)",
		"/" + "home/someone.linux/bin/sbbench env",
	})
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	w.Write([]byte("ok\n{\"msg\":\"Using search domains: [corp.example.com]\"}\n"))
	w.Close()
	stacks := filepath.Join(run, "flame", "stacks.gz")
	writeLines(t, stacks, nil)
	if err := os.WriteFile(stacks, gz.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(run, "broken.gz")
	writeLines(t, broken, []string{"not gzip"})
	want := []string{txt + ":2: author-path", stacks + ":2: search-domains", broken + ":0: unreadable-gzip"}
	if got := runDocsLint(t, txt, stacks, broken); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The docs and every tracked results/ file in this checkout pass.
func TestDocsLintRepo(t *testing.T) {
	if got := runDocsLint(t); got != nil {
		t.Errorf("hack/docs-lint.sh fails on the checkout:\n%s", strings.Join(got, "\n"))
	}
}
