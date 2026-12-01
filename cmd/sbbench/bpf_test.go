package main

import "testing"

// A filter in the shape that libseccomp writes: check the arch, then the syscall number, then an
// argument. Jumps count from the next instruction, as in the kernel.
var testFilter = []sockFilter{
	{bpfLD | bpfW | bpfABS, 0, 0, 4},    // 0: A = arch
	{bpfJMP | bpfJEQ, 0, 7, 0xc00000b7}, // 1: not aarch64: kill (9)
	{bpfLD | bpfW | bpfABS, 0, 0, 0},    // 2: A = nr
	{bpfJMP | bpfJEQ, 4, 0, 173},        // 3: getppid: allow (8)
	{bpfJMP | bpfJEQ, 0, 4, 92},         // 4: not personality: kill (9)
	{bpfLD | bpfW | bpfABS, 0, 0, 16},   // 5: A = args[0], low word
	{bpfJMP | bpfJEQ, 1, 0, 0xffffffff}, // 6: 0xffffffff: allow (8)
	{bpfRET | bpfK, 0, 0, 0x00050001},   // 7: EPERM
	{bpfRET | bpfK, 0, 0, 0x7fff0000},   // 8: allow
	{bpfRET | bpfK, 0, 0, 0x80000000},   // 9: kill
}

func TestRunBPF(t *testing.T) {
	const aarch64 = 0xc00000b7
	for _, c := range []struct {
		name   string
		d      seccompData
		action string
		steps  int
	}{
		{"getppid", seccompData{NR: 173, Arch: aarch64}, "allow", 5},
		{"personality(0xffffffff)", seccompData{NR: 92, Arch: aarch64, Args: [6]uint64{0xffffffff}}, "allow", 8},
		{"personality(5)", seccompData{NR: 92, Arch: aarch64, Args: [6]uint64{5}}, "errno 1", 8},
		{"another syscall", seccompData{NR: 1, Arch: aarch64}, "kill_process", 6},
		{"another arch", seccompData{NR: 173, Arch: 0xc000003e}, "kill_process", 3},
	} {
		ret, steps, err := runBPF(testFilter, c.d)
		if err != nil || seccompAction(ret) != c.action || steps != c.steps {
			t.Errorf("%s: %s in %d steps, %v; want %s in %d", c.name, seccompAction(ret), steps, err, c.action, c.steps)
		}
	}
}

// The scratch memory, X, the ALU and JSET, which libseccomp uses for 64-bit argument checks.
func TestRunBPFRegisters(t *testing.T) {
	prog := []sockFilter{
		{bpfLD | bpfIMM, 0, 0, 7},
		{bpfST, 0, 0, 3},
		{bpfLDX | bpfMEM, 0, 0, 3},      // X = 7
		{bpfLD | bpfIMM, 0, 0, 5},       // A = 5
		{bpfALU | 0x00 | bpfX, 0, 0, 0}, // A += X: 12
		{bpfALU | 0x50, 0, 0, 8},        // A &= 8: 8
		{bpfJMP | bpfJSET, 0, 1, 8},     // bit 3 set: next
		{bpfRET | bpfA, 0, 0, 0},        // return A
		{bpfRET | bpfK, 0, 0, 0},
	}
	if ret, steps, err := runBPF(prog, seccompData{}); err != nil || ret != 8 || steps != 8 {
		t.Fatalf("ret %d in %d steps, %v; want 8 in 8", ret, steps, err)
	}
	if _, _, err := runBPF([]sockFilter{{bpfLD | bpfW | bpfABS, 0, 0, 64}}, seccompData{}); err == nil {
		t.Error("a load past seccomp_data passed")
	}
	if _, _, err := runBPF([]sockFilter{{bpfLD | bpfIMM, 0, 0, 1}}, seccompData{}); err == nil {
		t.Error("a filter that runs off its end passed")
	}
}

// The kernel runs every filter and keeps the most restrictive result: kill over errno over allow,
// and on a tie the newest filter's.
func TestCallPaths(t *testing.T) {
	allow := []sockFilter{{bpfRET | bpfK, 0, 0, 0x7fff0000}}
	errno := []sockFilter{{bpfRET | bpfK, 0, 0, 0x00050001}}
	kill := []sockFilter{{bpfLD | bpfIMM, 0, 0, 0}, {bpfRET | bpfK, 0, 0, 0x80000000}}
	calls := map[string]seccompData{"x": {}}
	for _, c := range []struct {
		progs  [][]sockFilter
		action string
		steps  int
	}{
		{nil, "allow", 0},
		{[][]sockFilter{allow, errno}, "errno 1", 2},
		{[][]sockFilter{errno, kill, allow}, "kill_process", 4},
		// a tie between two errnos: the newest filter, the last in the list, wins
		{[][]sockFilter{errno, {{bpfRET | bpfK, 0, 0, 0x00050026}}}, "errno 38", 2},
	} {
		got, err := callPaths(c.progs, calls)
		if err != nil {
			t.Fatal(err)
		}
		if p := got["x"].(map[string]any); p["action"] != c.action || p["steps"] != c.steps {
			t.Errorf("%d filters: %v, want %s in %d", len(c.progs), p, c.action, c.steps)
		}
	}
}
