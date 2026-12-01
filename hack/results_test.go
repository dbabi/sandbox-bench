//go:build unix

package hack

import (
	"bytes"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/dbabi/sandbox-bench/internal/report"
)

// trackedResults returns the files under results/ that git tracks, relative to the checkout.
func trackedResults(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", "..", "ls-files", "results").Output()
	if err != nil {
		t.Skip("needs a git checkout:", err)
	}
	return strings.Fields(string(out))
}

// allowList reads "<path> <reason>" lines, where # starts a comment. A path with no reason fails.
func allowList(t *testing.T, name string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	list := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		p, why, _ := strings.Cut(l, " ")
		if strings.TrimSpace(why) == "" {
			t.Fatalf("%s: %s has no reason", name, p)
		}
		list[p] = why
	}
	return list
}

// Every tracked run directory under results/ has a row in results/README.md, so no run
// lands without saying what it is and whether it counts.
func TestResultsIndex(t *testing.T) {
	files := trackedResults(t)
	index, err := os.ReadFile("../results/README.md")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, f := range files {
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

var finishedLine = regexp.MustCompile(`(?m)^# finished \S+ status=(\d+)$`)

// finishedCleanly reports whether a commands.txt's last block, from its last "# sandbox-bench "
// header on, has a "# finished <UTC> status=<rc>" line, and every such line in it says status=0.
// hostload.sh and lima-baseline.sh append after bench.sh's line by design, and lima-baseline.sh
// writes a finished line of its own. A run that bench-resume.sh resumed has one header per try,
// and only the last try has to finish.
func finishedCleanly(log []byte) bool {
	if i := bytes.LastIndex(log, []byte("\n# sandbox-bench ")); i >= 0 {
		log = log[i:]
	}
	m := finishedLine.FindAllSubmatch(log, -1)
	for _, f := range m {
		if string(f[1]) != "0" {
			return false
		}
	}
	return len(m) > 0
}

// unfinishedRuns lists each commands.txt under root that does not finish cleanly and is not
// allowed, and each allowed one that now finishes cleanly or is not tracked.
func unfinishedRuns(root string, files []string, allowed map[string]string) []string {
	var bad []string
	seen := map[string]bool{}
	for _, f := range files {
		if path.Base(f) != "commands.txt" {
			continue
		}
		seen[f] = true
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			bad = append(bad, err.Error())
			continue
		}
		_, ok := allowed[f]
		if done := finishedCleanly(b); !done && !ok {
			bad = append(bad, f+": its last block has no '# finished <UTC> status=0' line")
		} else if done && ok {
			bad = append(bad, f+": finishes cleanly, so take it off the list")
		}
	}
	for f := range allowed {
		if !seen[f] {
			bad = append(bad, f+": listed, but not a tracked commands.txt")
		}
	}
	sort.Strings(bad)
	return bad
}

// A run counts only if it ended cleanly, so every other run log is listed with its reason.
func TestRunsFinished(t *testing.T) {
	const list = "testdata/results-unfinished.txt"
	if bad := unfinishedRuns("..", trackedResults(t), allowList(t, list)); len(bad) > 0 {
		t.Errorf("%s:\n  %s", list, strings.Join(bad, "\n  "))
	}
}

var reportLine = regexp.MustCompile(`(?m)^\S*sbbench\S* report ([^>#\n]*)`)

// staleReports lists each report.md under root that differs from a fresh render of the inputs
// that the last `sbbench report` line in its run's commands.txt names.
func staleReports(root string, files []string) []string {
	var bad []string
	for _, f := range files {
		if path.Base(f) != "report.md" {
			continue
		}
		dir := path.Dir(f)
		log, _ := os.ReadFile(filepath.Join(root, dir, "commands.txt"))
		m := reportLine.FindAllSubmatch(log, -1)
		if len(m) == 0 {
			bad = append(bad, f+": its commands.txt has no `sbbench report` line")
			continue
		}
		args := strings.Fields(string(m[len(m)-1][1]))
		baseline, inputs := "runc", []string(nil) // runc is cmdReport's default
		for i := 0; i < len(args); i++ {
			switch a := args[i]; {
			case a == "-baseline" && i+1 < len(args):
				baseline = args[i+1]
				i++
			case strings.HasPrefix(a, "-"):
				bad = append(bad, f+": unknown report flag "+a)
			default:
				inputs = append(inputs, filepath.Join(root, dir, path.Base(a)))
			}
		}
		d, err := report.Load(inputs...)
		if err != nil {
			bad = append(bad, f+": "+err.Error())
			continue
		}
		var got bytes.Buffer
		report.Markdown(&got, d, baseline)
		if want, _ := os.ReadFile(filepath.Join(root, f)); !bytes.Equal(got.Bytes(), want) {
			bad = append(bad, f+": differs from `sbbench report "+strings.Join(args, " ")+"` on its run dir")
		}
	}
	return bad
}

// A committed report.md matches its raw data, so neither was edited by hand.
func TestReportsCurrent(t *testing.T) {
	if bad := staleReports("..", trackedResults(t)); len(bad) > 0 {
		t.Errorf("regenerate these with the report command in their commands.txt:\n  %s", strings.Join(bad, "\n  "))
	}
}

// Both checks catch a tampered run: a missing finished line, an edited report and edited data.
// The records are the first lines of a real run.
func TestResultsChecksCatchTampering(t *testing.T) {
	real, err := os.ReadFile("../results/2026-11-30-m5-nested-fc-exec/latency.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	records := bytes.SplitAfter(real, []byte("\n"))[:6]
	root := t.TempDir()
	run := filepath.Join(root, "results", "run")
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.MkdirAll(run, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(run, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	log := "# sandbox-bench run run (quick), started 2026-11-30T15:06:25Z\n" +
		"/tmp/sandbox-bench-x/sbbench-linux-arm64 report /bench/results/run/latency.jsonl > /bench/results/run/report.md\n" +
		"# finished 2026-11-30T15:14:31Z status=0\n# hostload.sh exits\n"
	write("commands.txt", []byte(log))
	write("latency.jsonl", bytes.Join(records, nil))
	d, err := report.Load(filepath.Join(run, "latency.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var md bytes.Buffer
	report.Markdown(&md, d, "runc")
	write("report.md", md.Bytes())
	files := []string{"results/run/commands.txt", "results/run/latency.jsonl", "results/run/report.md"}
	if bad := slices.Concat(unfinishedRuns(root, files, nil), staleReports(root, files)); len(bad) > 0 {
		t.Fatalf("a clean run fails: %q", bad)
	}

	write("commands.txt", []byte(log+"# lima-baseline.sh run 5 started 2026-11-30T15:15:00Z\n# finished 2026-11-30T15:16:00Z status=1\n"))
	if bad := unfinishedRuns(root, files, nil); len(bad) != 1 {
		t.Errorf("a failed lima-baseline.sh after a clean bench.sh passes: %q", bad)
	}
	write("commands.txt", []byte(log+"# sandbox-bench run run (quick), resumed 2026-11-30T15:20:00Z\n"))
	if bad := unfinishedRuns(root, files, nil); len(bad) != 1 {
		t.Errorf("a resumed try that never finished passes: %q", bad)
	}
	if bad := unfinishedRuns(root, files, map[string]string{"results/run/commands.txt": "why"}); len(bad) != 0 {
		t.Errorf("a listed unfinished run fails: %q", bad)
	}
	write("commands.txt", []byte(log))
	if bad := unfinishedRuns(root, files, map[string]string{"results/run/commands.txt": "why"}); len(bad) != 1 {
		t.Errorf("a listed run that finishes cleanly passes: %q", bad)
	}

	write("report.md", bytes.Replace(md.Bytes(), []byte("|"), []byte("| "), 1))
	if bad := staleReports(root, files); len(bad) != 1 {
		t.Errorf("an edited report.md passes: %q", bad)
	}
	write("report.md", md.Bytes())
	write("latency.jsonl", bytes.Join(records[1:], nil))
	if bad := staleReports(root, files); len(bad) != 1 {
		t.Errorf("edited data passes: %q", bad)
	}
}

// results-diff.sh lets a pull request add run files, regenerate a report.md and edit the index,
// and fails on any other change or delete unless results-allow.txt gives a reason.
func TestResultsDiff(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile("results-diff.sh")
	if err != nil {
		t.Fatal(err)
	}
	write("hack/results-diff.sh", string(script))
	write("hack/testdata/results-allow.txt", "# none\n")
	write("results/README.md", "index\n")
	write("results/run/latency.jsonl", "{}\n")
	write("results/run/report.md", "old\n")
	write("results/run/vm-crash.txt", "Using search domains: [x]\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "base")
	base := git("rev-parse", "HEAD")
	diff := func(want int, change func()) {
		t.Helper()
		change()
		git("add", "-A")
		git("commit", "-qm", "change", "--allow-empty")
		cmd := exec.Command("bash", filepath.Join(dir, "hack/results-diff.sh"), base, "HEAD")
		out, _ := cmd.CombinedOutput()
		if got := cmd.ProcessState.ExitCode(); got != want {
			t.Errorf("exit %d, want %d:\n%s", got, want, out)
		}
		git("reset", "-q", "--hard", base)
	}
	diff(0, func() { write("results/run/flame/stacks.txt", "new\n"); write("results/run2/latency.jsonl", "{}\n") })
	diff(0, func() {
		write("results/run/report.md", "regenerated\n")
		write("results/README.md", "index, one more row\n")
	})
	diff(1, func() { write("results/run/latency.jsonl", "{}\n{}\n") })
	diff(1, func() { git("rm", "-q", "results/run/latency.jsonl") })
	diff(1, func() { git("mv", "results/run/latency.jsonl", "results/run/moved.jsonl") })
	diff(1, func() {
		write("results/run/vm-crash.txt", "Using search domains: <redacted>\n")
		write("hack/testdata/results-allow.txt", "results/run/vm-crash.txt\n")
	})
	diff(0, func() {
		write("results/run/vm-crash.txt", "Using search domains: <redacted>\n")
		write("hack/testdata/results-allow.txt", "results/run/vm-crash.txt the hostagent log named the Mac's DNS search domains\n")
	})
}
