package hack

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeLimactl is a bash script that defines limactl as a shell function and then sources
// vm.sh ($0), so vm.sh never runs a real limactl or touches a real VM. The function logs each
// call's arguments, tab-separated, one call per line. It prints the file $FAKE_LIST for list
// and returns $FAKE_SHELL_EXIT for shell.
const fakeLimactl = `limactl() {
  printf '%s\t' "$@" >> "$FAKE_LOG"
  echo >> "$FAKE_LOG"
  case $1 in
  list) cat "$FAKE_LIST" ;;
  shell) return "$FAKE_SHELL_EXIT" ;;
  esac
}
. "$0"`

func TestVMScript(t *testing.T) {
	repo, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if repo, err = filepath.EvalSymlinks(repo); err != nil { // vm.sh uses pwd -P
		t.Fatal(err)
	}
	vmsh := filepath.Join(repo, "hack", "vm.sh")
	if _, err := os.Stat(vmsh); err != nil { // bash reads vm.sh, so stat it for go test's cache
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin") // a second guard: keeps a Homebrew limactl off the PATH
	create := []string{"create", "--name", "sandbox-bench", "--tty=false",
		"--set", `.mounts[0].location = "` + repo + `" | .mounts[1].location = "` + repo + `/results"`,
		repo + "/vm/lima.yaml"}
	// More output than a pipe holds after the match, so a grep -q reading from limactl
	// exits while limactl is still writing.
	long := "sandbox-bench\n" + strings.Repeat("other-vm\n", 1<<17)
	for _, tc := range []struct {
		name      string
		list      string // limactl list -q output; "-" makes list fail
		shellExit string // exit status of the mount check in the VM
		verbs     string // limactl subcommands vm.sh runs, in order
		fail      bool
	}{
		{"no VMs", "", "0", "list create start shell", false},
		{"other VMs", "other-vm\n", "0", "list create start shell", false},
		{"existing VM in a long list", long, "0", "list start shell", false},
		{"list fails", "-", "0", "list create start shell", false},
		{"VM without the new mounts", "sandbox-bench\n", "1", "list start shell", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log, list := filepath.Join(dir, "log"), filepath.Join(dir, "list")
			if tc.list != "-" {
				if err := os.WriteFile(list, []byte(tc.list), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("bash", "-c", fakeLimactl, vmsh)
			cmd.Env = append(os.Environ(), "FAKE_LOG="+log, "FAKE_LIST="+list, "FAKE_SHELL_EXIT="+tc.shellExit)
			out, err := cmd.CombinedOutput()
			if tc.fail != (err != nil) {
				t.Fatalf("err = %v, want failure %v; output:\n%s", err, tc.fail, out)
			}
			if tc.fail && !strings.Contains(string(out), "vm.sh: ") {
				t.Errorf("no vm.sh error message in output:\n%s", out)
			}
			b, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			var verbs []string
			for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
				call := strings.Split(strings.TrimSuffix(line, "\t"), "\t")
				verbs = append(verbs, call[0])
				if call[0] == "create" && !reflect.DeepEqual(call, create) {
					t.Errorf("create call:\n got %q\nwant %q", call, create)
				}
			}
			if got := strings.Join(verbs, " "); got != tc.verbs {
				t.Errorf("limactl calls = %q, want %q", got, tc.verbs)
			}
		})
	}
}

func TestLimaTemplate(t *testing.T) {
	b, err := os.ReadFile("../vm/lima.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// hack/vm.sh sets these locations by index, so the order matters too.
	mounts := []map[string]string{
		{"location": "~/sandbox-bench", "mountPoint": "/bench", "writable": "false"},
		{"location": "~/sandbox-bench/results", "mountPoint": "/bench/results", "writable": "true"},
	}
	if got := yamlList(string(b), "mounts"); !reflect.DeepEqual(got, mounts) {
		t.Errorf("mounts:\n got %v\nwant %v", got, mounts)
	}
	ignoreAll := []map[string]string{{"guestIP": "0.0.0.0", "guestIPMustBeZero": "false",
		"proto": "any", "guestPortRange": "[1, 65535]", "ignore": "true"}}
	if got := yamlList(string(b), "portForwards"); !reflect.DeepEqual(got, ignoreAll) {
		t.Errorf("portForwards:\n got %v\nwant %v", got, ignoreAll)
	}
}

// yamlList returns the items of a top-level list in a flat YAML file like vm/lima.yaml,
// each as key to value, without quotes or comments.
func yamlList(src, key string) []map[string]string {
	var items []map[string]string
	in := false
	for _, line := range strings.Split(src, "\n") {
		if s := strings.TrimSpace(line); s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		line, _, _ = strings.Cut(line, " #")
		switch {
		case !strings.HasPrefix(line, " "):
			in = line == key+":"
		case !in:
		case strings.HasPrefix(line, "  - "):
			items = append(items, map[string]string{})
			fallthrough
		default:
			k, v, _ := strings.Cut(strings.TrimLeft(line, " -"), ":")
			items[len(items)-1][k] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return items
}
