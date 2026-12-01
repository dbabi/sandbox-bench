package sandbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// pagefaultMsg and removeMsg spell out struct uffd_msg (include/uapi/linux/userfaultfd.h)
// field by field, so the tests encode messages independently of decodeEvent.
type pagefaultMsg struct {
	Event          uint8
	Reserved1      uint8
	Reserved2      uint16
	Reserved3      uint32
	Flags, Address uint64
	Ptid           uint32
	_              uint32 // the arg union is 24 bytes
}

type removeMsg struct {
	Event      uint8
	Reserved1  uint8
	Reserved2  uint16
	Reserved3  uint32
	Start, End uint64
	_          uint64
}

func encodeMsg(t *testing.T, m any) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := binary.Write(&b, binary.NativeEndian, m); err != nil {
		t.Fatal(err)
	}
	if b.Len() != uffdMsgSize {
		t.Fatalf("struct uffd_msg is %d bytes here, want %d", b.Len(), uffdMsgSize)
	}
	return b.Bytes()
}

// An ioctl number carries the size of its argument in bits 16 to 29.
func TestUffdABI(t *testing.T) {
	if got, want := uintptr(uffdioCopy>>16&0x3fff), unsafe.Sizeof(uffdioCopyArg{}); got != want {
		t.Errorf("UFFDIO_COPY takes %d bytes, uffdioCopyArg has %d", got, want)
	}
	if got, want := uintptr(uffdioUnregister>>16&0x3fff), unsafe.Sizeof(uffdioRange{}); got != want {
		t.Errorf("UFFDIO_UNREGISTER takes %d bytes, uffdioRange has %d", got, want)
	}
}

func TestDecodeEvent(t *testing.T) {
	pf := decodeEvent(encodeMsg(t, pagefaultMsg{Event: 0x12, Flags: 1, Address: 0xffff_8000_1234, Ptid: 77}))
	if pf != (uffdEvent{kind: uffdEventPagefault, addr: 0xffff_8000_1234}) {
		t.Errorf("page fault decoded as %+v", pf)
	}
	rm := decodeEvent(encodeMsg(t, removeMsg{Event: 0x15, Start: 0x7f00_0000_0000, End: 0x7f00_0020_0000}))
	if rm != (uffdEvent{kind: uffdEventRemove, start: 0x7f00_0000_0000, end: 0x7f00_0020_0000}) {
		t.Errorf("remove decoded as %+v", rm)
	}
}

func TestParseRegions(t *testing.T) {
	// The shape Firecracker v1.18 sends for a 256 MiB guest: one region, page_size_kib too.
	one := fmt.Sprintf(`[{"base_host_virt_addr":%d,"size":%d,"offset":0,"page_size":4096,"page_size_kib":4096}]`,
		uint64(0xffff_a000_0000), 256<<20)
	rs, err := parseRegions([]byte(one), 256<<20)
	if err != nil || len(rs) != 1 || rs[0] != (uffdRegion{Base: 0xffff_a000_0000, Size: 256 << 20, PageSize: 4096}) {
		t.Fatalf("got %+v, %v", rs, err)
	}
	two := `[{"base_host_virt_addr":65536,"size":8192,"offset":0,"page_size":4096},
		{"base_host_virt_addr":1048576,"size":4096,"offset":8192,"page_size":4096}]`
	if rs, err := parseRegions([]byte(two), 12288); err != nil || len(rs) != 2 || rs[1].Offset != 8192 {
		t.Fatalf("got %+v, %v", rs, err)
	}
	for _, c := range []struct {
		json string
		size uint64
	}{
		{`{}`, 4096},   // not a list
		{`null`, 4096}, // no regions
		{`[]`, 4096},
		{`[{"base_host_virt_addr":4096,"size":4096,"offset":0,"page_size":0}]`, 4096},
		{`[{"base_host_virt_addr":6144,"size":6144,"offset":0,"page_size":3072}]`, 6144}, // not a power of two
		{`[{"base_host_virt_addr":100,"size":4096,"offset":0,"page_size":4096}]`, 4096},  // base not page aligned
		{`[{"base_host_virt_addr":4096,"size":100,"offset":0,"page_size":4096}]`, 100},   // size not page aligned
		{`[{"base_host_virt_addr":4096,"size":8192,"offset":0,"page_size":4096}]`, 4096}, // past the end of the file
		{`[{"base_host_virt_addr":4096,"size":4096,"offset":18446744073709547520,"page_size":4096}]`, 4096},
		{`[{"base_host_virt_addr":4096,"size":4096,"offset":0,"page_size":4096}]`, 8192}, // half the file left out
	} {
		if rs, err := parseRegions([]byte(c.json), c.size); err == nil {
			t.Errorf("%s accepted for a %d-byte file: %+v", c.json, c.size, rs)
		}
	}
}

func TestPageFor(t *testing.T) {
	const pg = 4096
	rs := []uffdRegion{
		{Base: 0x10000, Size: 2 * pg, Offset: 0, PageSize: pg},
		{Base: 0x40000, Size: 4 * pg, Offset: 2 * pg, PageSize: pg},
	}
	for _, c := range []struct {
		addr, dst, off uint64
		ok             bool
	}{
		{0x10000, 0x10000, 0, true},
		{0x11fff, 0x11000, pg, true},     // the last byte of the first region
		{0x42abc, 0x42000, 4 * pg, true}, // third page of the second region, which starts 2 pages into the file
		{0x0ffff, 0, 0, false},
		{0x12000, 0, 0, false}, // between the regions
		{0x44000, 0, 0, false},
	} {
		dst, off, size, ok := pageFor(rs, c.addr)
		if ok != c.ok || ok && (dst != c.dst || off != c.off || size != pg) {
			t.Errorf("pageFor(%#x) = %#x, %#x, %d, %v; want %#x, %#x, %v", c.addr, dst, off, size, ok, c.dst, c.off, c.ok)
		}
	}
	huge := []uffdRegion{{Base: 0x200000, Size: 4 << 20, PageSize: 2 << 20}}
	if dst, off, size, ok := pageFor(huge, 0x512345); !ok || dst != 0x400000 || off != 0x200000 || size != 2<<20 {
		t.Errorf("2 MiB page: %#x, %#x, %d, %v", dst, off, size, ok)
	}
}

// pipe returns a pipe that stands in for a userfaultfd: a real descriptor to pass over a socket.
func pipe(t *testing.T) (r, w int) {
	t.Helper()
	var p [2]int
	if err := syscall.Pipe2(p[:], syscall.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Close(p[0]); _ = syscall.Close(p[1]) })
	return p[0], p[1]
}

// TestRecvHandshake sends the handshake over a socket pair as Firecracker does: the
// mappings in one message, with the userfaultfd as SCM_RIGHTS.
func TestRecvHandshake(t *testing.T) {
	const mappings = `[{"base_host_virt_addr":65536,"size":8192,"offset":0,"page_size":4096,"page_size_kib":4096}]`
	for _, c := range []struct {
		name, msg string
		fds       int
		err       string
	}{
		{"one fd", mappings, 1, ""},
		{"no fd", mappings, 0, "want one file descriptor, got 0"},
		{"two fds", mappings, 2, "want one file descriptor"},
		{"bad json", `[{"base_host_virt_addr":`, 1, "uffd mappings"},
	} {
		t.Run(c.name, func(t *testing.T) {
			sp, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			f := os.NewFile(uintptr(sp[0]), "handler end")
			nc, err := net.FileConn(f) // a copy of the descriptor
			_ = f.Close()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = nc.Close(); _ = syscall.Close(sp[1]) })
			r, w := pipe(t)
			var oob []byte
			if c.fds > 0 {
				oob = syscall.UnixRights(slices.Repeat([]int{r}, c.fds)...)
			}
			if err := syscall.Sendmsg(sp[1], []byte(c.msg), oob, nil, 0); err != nil {
				t.Fatal(err)
			}
			fd, rs, err := recvHandshake(nc.(*net.UnixConn), 8192)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("want an error with %q, got %v", c.err, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(fd)
			if len(rs) != 1 || rs[0].Base != 65536 || rs[0].Size != 8192 {
				t.Errorf("mappings %+v", rs)
			}
			// The descriptor that came over is the pipe: a byte written to the pipe comes out of it.
			if _, err := syscall.Write(w, []byte{'x'}); err != nil {
				t.Fatal(err)
			}
			b := make([]byte, 1)
			if n, err := syscall.Read(fd, b); n != 1 || b[0] != 'x' || err != nil {
				t.Fatalf("read %d %q %v from the received descriptor", n, b, err)
			}
		})
	}
}

// startServer serves file as the snapshot memory file. Its onFail closes the returned channel.
func startServer(t *testing.T, file []byte) (*uffdServer, string, chan struct{}) {
	t.Helper()
	dir := t.TempDir()
	mem := filepath.Join(dir, "mem")
	if err := os.WriteFile(mem, file, 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "uffd.sock")
	failed := make(chan struct{})
	u, err := serveUffd(sock, mem, func() { close(failed) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = u.Close() }) // a second Close is harmless
	return u, sock, failed
}

// fakeVMM connects to sock and sends the handshake as Firecracker does, with fd as the
// userfaultfd. It returns once the server has read the handshake and closed its end.
func fakeVMM(t *testing.T, sock, mappings string, fd int) {
	t.Helper()
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() }) // Firecracker never closes its end either
	if _, _, err := c.WriteMsgUnix([]byte(mappings), syscall.UnixRights(fd), nil); err != nil {
		t.Fatal(err)
	}
	if err := c.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil { // an upper bound, not a target
		t.Fatal(err)
	}
	if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil || os.IsTimeout(err) {
		t.Fatalf("server did not close the handshake connection: %d bytes, %v", n, err)
	}
}

// closeWithin closes u and fails the test if that takes more than 30 s.
func closeWithin(t *testing.T, u *uffdServer) error {
	t.Helper()
	errc := make(chan error, 1)
	go func() { errc <- u.Close() }()
	select {
	case err := <-errc:
		return err
	case <-time.After(30 * time.Second): // an upper bound, not a target
		t.Fatal("Close did not return: the serving goroutine is stuck")
		return nil
	}
}

func TestUffdServerStops(t *testing.T) {
	const mappings = `[{"base_host_virt_addr":65536,"size":8192,"offset":0,"page_size":4096}]`
	t.Run("before Firecracker connects", func(t *testing.T) {
		u, sock, failed := startServer(t, make([]byte, 8192))
		if err := closeWithin(t, u); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(sock); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("socket left behind: %v", err)
		}
		select {
		case <-failed:
			t.Error("Close counted as a failure")
		default:
		}
	})
	t.Run("while waiting for faults", func(t *testing.T) {
		u, sock, failed := startServer(t, make([]byte, 8192))
		r, _ := pipe(t)
		fakeVMM(t, sock, mappings, r)
		if err := closeWithin(t, u); err != nil {
			t.Fatal(err)
		}
		select {
		case <-failed:
			t.Error("Close counted as a failure")
		default:
		}
	})
}

// A serving failure calls onFail, which kills the VMM in Start, and Close returns it.
func TestUffdServerFails(t *testing.T) {
	const mappings = `[{"base_host_virt_addr":65536,"size":8192,"offset":0,"page_size":4096}]`
	for _, c := range []struct {
		name, mappings string
		msg            any // written to the stand-in userfaultfd: raw bytes, or a message struct
		err            string
	}{
		{"mappings that miss the file", `[{"base_host_virt_addr":65536,"size":4096,"offset":0,"page_size":4096}]`, nil,
			"cover 4096 bytes of a 8192-byte memory file"},
		{"fault outside guest memory", mappings, pagefaultMsg{Event: 0x12, Address: 0x1000}, "serve fault at 0x1000: outside guest memory"},
		{"copy refused", mappings, pagefaultMsg{Event: 0x12, Address: 65536 + 100}, syscall.ENOTTY.Error()}, // a pipe takes no UFFDIO_COPY
		{"unexpected event", mappings, removeMsg{Event: 0x13}, "unexpected userfaultfd event 0x13"},         // UFFD_EVENT_FORK
		{"part of a message", mappings, []byte("half a message"), "read 14 bytes from userfaultfd"},
	} {
		t.Run(c.name, func(t *testing.T) {
			u, sock, failed := startServer(t, make([]byte, 8192))
			r, w := pipe(t)
			fakeVMM(t, sock, c.mappings, r)
			if c.msg != nil {
				b, raw := c.msg.([]byte)
				if !raw {
					b = encodeMsg(t, c.msg)
				}
				if _, err := syscall.Write(w, b); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-failed:
			case <-time.After(30 * time.Second): // an upper bound, not a target
				t.Fatal("onFail was not called")
			}
			if err := closeWithin(t, u); err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("want an error with %q, got %v", c.err, err)
			}
		})
	}
}

// userfaultfd opens a userfaultfd for faults from user mode only, which any process may
// open (UFFD_USER_MODE_ONLY), and enables UFFD_EVENT_REMOVE as Firecracker does. It skips
// the test where the kernel has no userfaultfd. The returned func closes the descriptor once.
func userfaultfd(t *testing.T) (int, func()) {
	t.Helper()
	// __NR_userfaultfd in arch/x86/entry/syscalls/syscall_64.tbl and include/uapi/asm-generic/unistd.h
	nr := map[string]uintptr{"amd64": 323, "arm64": 282}[runtime.GOARCH]
	if nr == 0 {
		t.Skip("no userfaultfd syscall number for " + runtime.GOARCH)
	}
	const userModeOnly = 1 // UFFD_USER_MODE_ONLY
	r, _, errno := syscall.Syscall(nr, syscall.O_CLOEXEC|syscall.O_NONBLOCK|userModeOnly, 0, 0)
	if errno != 0 {
		t.Skipf("userfaultfd: %v", errno)
	}
	fd := int(r)
	closeFD := sync.OnceFunc(func() { _ = syscall.Close(fd) })
	t.Cleanup(closeFD)
	api := struct{ api, features, ioctls uint64 }{api: 0xaa, features: 1 << 3} // UFFD_API, UFFD_FEATURE_EVENT_REMOVE
	if err := rawIoctl(fd, uffdioAPI, unsafe.Pointer(&api)); err != nil {
		t.Fatalf("UFFDIO_API: %v", err)
	}
	return fd, closeFD
}

// The ioctls that Firecracker, not the server, runs: _IOWR(UFFDIO, _UFFDIO_API, struct
// uffdio_api) and _IOWR(UFFDIO, _UFFDIO_REGISTER, struct uffdio_register).
const uffdioAPI, uffdioRegister = 0xc018aa3f, 0xc020aa00

func rawIoctl(fd int, req uintptr, arg unsafe.Pointer) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

// TestUffdServesFaults runs the server against a real userfaultfd. The test stands in for
// Firecracker: it registers an anonymous mapping as guest memory and sends the handshake.
func TestUffdServesFaults(t *testing.T) {
	uffd, closeUffd := userfaultfd(t)
	pg := os.Getpagesize()
	guest, err := syscall.Mmap(-1, 0, 4*pg, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Munmap(guest) })
	base := uint64(uintptr(unsafe.Pointer(&guest[0])))
	reg := struct{ start, len, mode, ioctls uint64 }{start: base, len: uint64(4 * pg), mode: 1} // UFFDIO_REGISTER_MODE_MISSING
	if err := rawIoctl(uffd, uffdioRegister, unsafe.Pointer(&reg)); err != nil {
		t.Fatalf("UFFDIO_REGISTER: %v", err)
	}
	file := make([]byte, 4*pg) // page i is full of 'a'+i
	for i := range file {
		file[i] = 'a' + byte(i/pg)
	}
	u, sock, failed := startServer(t, file)
	fakeVMM(t, sock, fmt.Sprintf(`[{"base_host_virt_addr":%d,"size":%d,"offset":0,"page_size":%d,"page_size_kib":%d}]`,
		base, 4*pg, pg, pg), uffd)

	// access runs f in a goroutine, since each fault blocks it until the server copies the page
	// in. If the server never does, closing every copy of the userfaultfd lets the kernel finish
	// the access, so the test fails instead of hanging.
	access := func(f func() ([]byte, error)) []byte {
		t.Helper()
		type result struct {
			b   []byte
			err error
		}
		ch := make(chan result, 1)
		go func() { b, err := f(); ch <- result{b, err} }()
		var r result
		select {
		case r = <-ch:
		case <-time.After(30 * time.Second): // an upper bound, not a target
			_ = u.Close()
			closeUffd()
			<-ch
			t.Fatal("a fault was not served")
		}
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.b
	}
	got := access(func() ([]byte, error) {
		guest[pg+1] = 'Z' // a write fault
		return []byte{guest[2*pg+7], guest[0], guest[pg], guest[pg+1]}, nil
	})
	if string(got) != "cabZ" {
		t.Fatalf("guest reads %q, want %q", got, "cabZ")
	}
	if !bytes.Equal(guest[2*pg:3*pg], file[2*pg:3*pg]) {
		t.Fatal("page 2 of the guest differs from page 2 of the file")
	}
	// A balloon's madvise sends UFFD_EVENT_REMOVE. After it, the page must read as zeros, not
	// as the file's page.
	got = access(func() ([]byte, error) {
		if err := syscall.Madvise(guest[2*pg:3*pg], syscall.MADV_DONTNEED); err != nil {
			return nil, err
		}
		return []byte{guest[2*pg+7]}, nil
	})
	if got[0] != 0 {
		t.Fatalf("a removed page reads %q, want a zero page", got)
	}
	if err := closeWithin(t, u); err != nil {
		t.Fatal(err)
	}
	if n := u.pages.Load(); n != 3 {
		t.Errorf("served %d pages, want 3", n)
	}
	select {
	case <-failed:
		t.Error("onFail was called")
	default:
	}
}

// TestIntegrationUffd restores one Python snapshot twice with the Uffd backend. Run as root
// on a provisioned VM: SANDBOX_BENCH_INTEGRATION=1 ./sandbox.test -test.run IntegrationUffd -test.v
func TestIntegrationUffd(t *testing.T) {
	if os.Getenv("SANDBOX_BENCH_INTEGRATION") == "" {
		t.Skip("set SANDBOX_BENCH_INTEGRATION=1 on a provisioned VM")
	}
	const state, root, parent = "/var/lib/sandbox-bench", "/sys/fs/cgroup", "sandbox-bench-test-uffd"
	if err := EnsureCgroupParent(root, parent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(filepath.Join(root, parent)) })
	fc := &Firecracker{Label: "firecracker", Bin: "firecracker", Kernel: state + "/fc/vmlinux", Rootfs: state + "/fc/rootfs.ext4",
		StateDir: t.TempDir(), CgroupRoot: root, CgroupName: parent, VCPUs: 1, MemMiB: 256}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	w := Workloads("", "", "")["python"]
	dir := t.TempDir()
	if _, err := MakeSnapshot(ctx, fc, w, dir); err != nil {
		t.Fatal(err)
	}
	r := *fc
	r.Label, r.SnapshotDir, r.Uffd = "firecracker-restore-uffd", dir, true
	for i := range 2 { // two restores of one snapshot, each with its own server, must both answer
		var tm Timer
		sb, err := r.Start(ctx, fmt.Sprintf("sandbox-bench-it-uffd-%d", i), w, &tm)
		if err != nil {
			t.Fatal(err)
		}
		pages := sb.(PageServer).PagesServed()
		if err := sb.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		if pages == 0 {
			t.Error("the REPL answered, but no page was served")
		}
		t.Logf("marks %+v, %d pages served", tm.Marks, pages)
	}
}
