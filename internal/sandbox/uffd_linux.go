package sandbox

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// The userfaultfd ABI, from include/uapi/linux/userfaultfd.h. arm64 and amd64 share the
// asm-generic ioctl encoding, so these numbers hold on both.
const (
	uffdMsgSize        = 32   // sizeof(struct uffd_msg), which is __packed
	uffdEventPagefault = 0x12 // UFFD_EVENT_PAGEFAULT
	uffdEventRemove    = 0x15 // UFFD_EVENT_REMOVE

	uffdioUnregister = 0x8010aa01 // _IOR(UFFDIO, _UFFDIO_UNREGISTER, struct uffdio_range)
	uffdioCopy       = 0xc028aa03 // _IOWR(UFFDIO, _UFFDIO_COPY, struct uffdio_copy)
)

// uffdioRange is struct uffdio_range.
type uffdioRange struct{ start, len uint64 }

// uffdioCopyArg is struct uffdio_copy. The kernel writes copy.
type uffdioCopyArg struct {
	dst, src, len, mode uint64
	copy                int64
}

// uffdRegion is one guest memory region in Firecracker's handshake: GuestRegionUffdMapping
// in src/vmm/src/persist.rs, v1.18.0. Every field is in bytes. The deprecated page_size_kib
// repeats page_size, also in bytes, so it is ignored.
type uffdRegion struct {
	Base     uint64 `json:"base_host_virt_addr"` // where the region starts in the VMM
	Size     uint64 `json:"size"`
	Offset   uint64 `json:"offset"` // where it starts in the memory file
	PageSize uint64 `json:"page_size"`
}

// parseRegions decodes the handshake's mappings and checks them against a memory file of
// memSize bytes: each region is page aligned and inside the file, and together they cover it.
func parseRegions(b []byte, memSize uint64) ([]uffdRegion, error) {
	var rs []uffdRegion
	if err := json.Unmarshal(b, &rs); err != nil {
		return nil, fmt.Errorf("uffd mappings: %w", err)
	}
	var total uint64
	for _, r := range rs {
		ps := r.PageSize
		if ps == 0 || ps&(ps-1) != 0 || r.Base%ps != 0 || r.Size == 0 || r.Size%ps != 0 ||
			r.Offset > memSize || r.Size > memSize-r.Offset {
			return nil, fmt.Errorf("uffd mapping %+v does not fit a %d-byte memory file", r, memSize)
		}
		total += r.Size
	}
	if len(rs) == 0 || total != memSize {
		return nil, fmt.Errorf("uffd mappings cover %d bytes of a %d-byte memory file", total, memSize)
	}
	return rs, nil
}

// pageFor maps a faulting address in the VMM to the start of its page there and that
// page's offset in the memory file.
func pageFor(rs []uffdRegion, addr uint64) (dst, off, size uint64, ok bool) {
	for _, r := range rs {
		if addr >= r.Base && addr-r.Base < r.Size {
			dst = addr &^ (r.PageSize - 1)
			return dst, r.Offset + dst - r.Base, r.PageSize, true
		}
	}
	return 0, 0, 0, false
}

// uffdEvent is the part of a struct uffd_msg that the server acts on.
type uffdEvent struct {
	kind       uint8  // UFFD_EVENT_*
	addr       uint64 // page fault: arg.pagefault.address
	start, end uint64 // remove: arg.remove.start and arg.remove.end
}

// decodeEvent decodes one struct uffd_msg: the event in byte 0, then the arg union from
// byte 8. A page fault has flags, then address; a remove has start, then end.
func decodeEvent(m []byte) uffdEvent {
	e := uffdEvent{kind: m[0]}
	switch e.kind {
	case uffdEventPagefault:
		e.addr = binary.NativeEndian.Uint64(m[16:])
	case uffdEventRemove:
		e.start, e.end = binary.NativeEndian.Uint64(m[8:]), binary.NativeEndian.Uint64(m[16:])
	}
	return e
}

// uffdServer is the page fault handler of one restored microVM. During PUT /snapshot/load,
// Firecracker connects to its socket and sends the userfaultfd of the guest memory with the
// memory layout. The server then copies in each page the guest touches, from the snapshot
// memory file (docs/snapshotting/handling-page-faults-on-snapshot-resume.md, v1.18.0).
type uffdServer struct {
	mem    []byte // the memory file, mapped read-only and private
	pages  atomic.Int64
	cancel context.CancelFunc
	done   chan struct{} // closed once the serving goroutine has returned
	err    error         // why serving failed; written before done is closed
}

var _ PageServer = (*fcSandbox)(nil)

// PagesServed implements PageServer.
func (s *fcSandbox) PagesServed() int64 {
	if s.uffd == nil {
		return 0
	}
	return s.uffd.pages.Load()
}

// serveUffd maps memPath, listens on sock, and serves from a goroutine until Close. If
// serving fails it calls onFail, so that a guest waiting on a page dies instead of hanging.
func serveUffd(sock, memPath string, onFail func()) (*uffdServer, error) {
	mem, err := mapFile(memPath)
	if err != nil {
		return nil, err
	}
	_ = os.Remove(sock) // left by a killed run
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		return nil, errors.Join(err, syscall.Munmap(mem))
	}
	ctx, cancel := context.WithCancel(context.Background())
	u := &uffdServer{mem: mem, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(u.done)
		if err := u.run(ctx, ln); err != nil && ctx.Err() == nil {
			u.err = err
			onFail()
		}
	}()
	return u, nil
}

// Close stops serving, waits for the goroutine and unmaps the file. It returns why serving
// failed, if it did. Close only after the VMM is gone: no fault is served after Close.
func (u *uffdServer) Close() error {
	u.cancel()
	<-u.done
	return errors.Join(u.err, syscall.Munmap(u.mem))
}

// run takes Firecracker's connection and handshake, then serves faults. Cancelling ctx
// closes whatever run waits on, so it returns at once.
func (u *uffdServer) run(ctx context.Context, ln *net.UnixListener) error {
	context.AfterFunc(ctx, func() { _ = ln.Close() })
	conn, err := ln.AcceptUnix()
	_ = ln.Close() // one VMM per socket; Close also removes the socket file
	if err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { _ = conn.Close() })
	fd, rs, err := recvHandshake(conn, uint64(len(u.mem)))
	_ = conn.Close() // Firecracker sends nothing after the handshake
	if err != nil {
		return err
	}
	// The kernel polls a userfaultfd only in non-blocking mode, and a blocking read could not
	// be interrupted by Close. Firecracker sets the flag; set it here too.
	if err := syscall.SetNonblock(fd, true); err != nil {
		return errors.Join(err, syscall.Close(fd))
	}
	f := os.NewFile(uintptr(fd), "userfaultfd")
	defer f.Close()
	context.AfterFunc(ctx, func() { _ = f.Close() })
	return u.serve(f, rs)
}

// recvHandshake reads Firecracker's one message: the mappings as JSON, with the
// userfaultfd as SCM_RIGHTS.
func recvHandshake(c *net.UnixConn, memSize uint64) (int, []uffdRegion, error) {
	b, oob := make([]byte, 64<<10), make([]byte, syscall.CmsgSpace(4))
	n, oobn, flags, _, err := c.ReadMsgUnix(b, oob)
	if err != nil {
		return -1, nil, fmt.Errorf("uffd handshake: %w", err)
	}
	var fds []int
	cms, _ := syscall.ParseSocketControlMessage(oob[:oobn])
	for _, cm := range cms {
		got, _ := syscall.ParseUnixRights(&cm)
		fds = append(fds, got...)
	}
	if len(fds) != 1 || flags&syscall.MSG_CTRUNC != 0 {
		for _, fd := range fds {
			_ = syscall.Close(fd)
		}
		return -1, nil, fmt.Errorf("uffd handshake: want one file descriptor, got %d", len(fds))
	}
	rs, err := parseRegions(b[:n], memSize)
	if err != nil {
		_ = syscall.Close(fds[0])
		return -1, nil, err
	}
	return fds[0], rs, nil
}

// serve resolves the faults on f until f is closed or the VMM is gone. Each fault gets the
// one page that holds its address.
func (u *uffdServer) serve(f *os.File, rs []uffdRegion) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	buf := make([]byte, 64*uffdMsgSize)
	var faults []uint64 // addresses to serve; after a pass, the ones that got EAGAIN
	for {
		var n int
		var rerr error
		retry := len(faults) > 0
		if err := rc.Read(func(fd uintptr) bool {
			n, rerr = syscall.Read(int(fd), buf)
			// Faults left for a retry wait on an event that is queued already, so only
			// read what is there.
			return rerr != syscall.EAGAIN || retry
		}); err != nil {
			return err
		}
		if rerr != nil && rerr != syscall.EAGAIN {
			return fmt.Errorf("read userfaultfd: %w", rerr)
		}
		if rerr == nil && (n == 0 || n%uffdMsgSize != 0) { // a userfaultfd reads whole messages; 0 would spin
			return fmt.Errorf("read %d bytes from userfaultfd", n)
		}
		for i := 0; i+uffdMsgSize <= n; i += uffdMsgSize {
			switch e := decodeEvent(buf[i : i+uffdMsgSize]); e.kind {
			case uffdEventPagefault:
				faults = append(faults, e.addr)
			case uffdEventRemove:
				// A balloon took the range. Unregistered, its next faults get zero pages from
				// the kernel instead of stale pages from the file, as the Firecracker docs ask.
				r := uffdioRange{e.start, e.end - e.start}
				if err := ioctl(rc, uffdioUnregister, unsafe.Pointer(&r)); err != nil {
					return fmt.Errorf("unregister removed range %#x-%#x: %w", e.start, e.end, err)
				}
			default:
				return fmt.Errorf("unexpected userfaultfd event %#x", e.kind)
			}
		}
		left := faults[:0]
		for _, addr := range faults {
			switch err := u.copyPage(rc, rs, addr); err {
			case nil:
				u.pages.Add(1)
			case syscall.EAGAIN: // a remove event is not complete yet; retry after the next read
				left = append(left, addr)
			case syscall.EEXIST, syscall.ENOENT: // an earlier fault got the page, or it was unregistered
			case syscall.ESRCH: // the VMM has exited
				return nil
			default:
				return fmt.Errorf("serve fault at %#x: %w", addr, err)
			}
		}
		faults = left
	}
}

// copyPage copies the page that holds addr from the memory file into the guest, which
// wakes the faulting thread. An ioctl failure comes back as the bare errno.
func (u *uffdServer) copyPage(rc syscall.RawConn, rs []uffdRegion, addr uint64) error {
	dst, off, size, ok := pageFor(rs, addr)
	if !ok {
		return errors.New("outside guest memory")
	}
	arg := uffdioCopyArg{dst: dst, src: uint64(uintptr(unsafe.Pointer(&u.mem[off]))), len: size}
	return ioctl(rc, uffdioCopy, unsafe.Pointer(&arg))
}

// ioctl runs ioctl(2) on the file behind rc and returns its errno, or nil.
func ioctl(rc syscall.RawConn, req uintptr, arg unsafe.Pointer) error {
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

// mapFile maps path read-only and private. A page is read from the file only when the
// server first copies it.
func mapFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close() // the mapping outlives the descriptor
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	mem, err := syscall.Mmap(int(f.Fd()), 0, int(st.Size()), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return nil, fmt.Errorf("map %s: %w", path, err)
	}
	return mem, nil
}
