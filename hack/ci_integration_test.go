//go:build unix

package hack

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ci-integration.sh passes only when the named test passed and nothing skipped. A fake go
// writes a test binary that prints $FAKE_OUT and exits $FAKE_RC, and a fake sudo runs it.
func TestCIIntegration(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	for name, body := range map[string]string{
		"go":   "#!/bin/sh\n# go test -c -o <file> <pkg>\nprintf '#!/bin/sh\\nprintf \"%%b\" \"$FAKE_OUT\"\\nexit $FAKE_RC\\n' > \"$4\"\nchmod +x \"$4\"\n",
		"sudo": "#!/bin/sh\nexec env \"$@\"\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, out, rc, err string
		ok                 bool
	}{
		{"pass", `=== RUN   TestX\n    --- PASS: TestX/sub (0.00s)\n--- PASS: TestX (0.01s)\nPASS\n`, "0", "", true},
		{"skip", `=== RUN   TestX\n--- SKIP: TestX (0.00s)\nPASS\n`, "0", "a test skipped", false},
		{"subtest skipped", `    --- SKIP: TestX/sub (0.00s)\n--- PASS: TestX (0.01s)\n`, "0", "a test skipped", false},
		{"another test passed", `--- PASS: TestXY (0.01s)\n    --- PASS: TestX (0.00s)\n`, "0", "no '--- PASS: TestX' line", false},
		{"fail", `--- FAIL: TestX (0.01s)\nFAIL\n`, "1", "", false},
	} {
		cmd := exec.Command("bash", "ci-integration.sh", "^TestX$", "TestX")
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "FAKE_OUT="+c.out, "FAKE_RC="+c.rc)
		out, err := cmd.CombinedOutput()
		if (err == nil) != c.ok || !strings.Contains(string(out), c.err) {
			t.Errorf("%s: err %v, want ok=%v and %q:\n%s", c.name, err, c.ok, c.err, out)
		}
	}
}
