package main

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// sockFilter is struct sock_filter from include/uapi/linux/filter.h: one classic BPF instruction.
type sockFilter struct {
	Code   uint16
	Jt, Jf uint8
	K      uint32
}

// seccompData is struct seccomp_data from include/uapi/linux/seccomp.h, what a filter reads.
type seccompData struct {
	NR   int32
	Arch uint32
	IP   uint64
	Args [6]uint64
}

// Classic BPF opcode fields, from include/uapi/linux/filter.h and bpf_common.h.
const (
	bpfLD, bpfLDX, bpfST, bpfSTX, bpfALU, bpfJMP, bpfRET, bpfMISC = 0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07
	bpfW, bpfIMM, bpfABS, bpfMEM, bpfLEN                          = 0x00, 0x00, 0x20, 0x60, 0x80
	bpfK, bpfX, bpfA                                              = 0x00, 0x08, 0x10
	bpfJA, bpfJEQ, bpfJGT, bpfJGE, bpfJSET                        = 0x00, 0x10, 0x20, 0x30, 0x40
	bpfTAX, bpfTXA                                                = 0x00, 0x80
)

// word is the little-endian 32-bit word at off in d, as BPF_LD|BPF_W|BPF_ABS reads it on arm64
// and amd64.
func (d seccompData) word(off uint32) (uint32, bool) {
	var b [64]byte
	binary.LittleEndian.PutUint32(b[0:], uint32(d.NR))
	binary.LittleEndian.PutUint32(b[4:], d.Arch)
	binary.LittleEndian.PutUint64(b[8:], d.IP)
	for i, a := range d.Args {
		binary.LittleEndian.PutUint64(b[16+8*i:], a)
	}
	if off%4 != 0 || off > 60 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b[off:]), true
}

// runBPF runs a seccomp filter on d with classic BPF semantics, and returns the filter's return
// value and how many classic instructions ran on the way. It knows the instructions that
// seccomp_check_filter in kernel/seccomp.c lets a filter use. The kernel itself converts the
// filter to eBPF first (bpf_prepare_filter in net/core/filter.c) and JIT-compiles it where it
// can, so it runs the same path in a few more, different instructions.
func runBPF(prog []sockFilter, d seccompData) (ret uint32, steps int, err error) {
	var a, x uint32
	var mem [16]uint32
	for pc := 0; pc < len(prog); pc++ {
		ins := prog[pc]
		steps++
		src := ins.K
		if ins.Code&bpfX != 0 {
			src = x
		}
		switch class := ins.Code & 0x07; {
		case ins.Code == bpfLD|bpfW|bpfABS:
			v, ok := d.word(ins.K)
			if !ok {
				return 0, steps, fmt.Errorf("pc %d: load at %d", pc, ins.K)
			}
			a = v
		case ins.Code == bpfLD|bpfW|bpfLEN:
			a = 64
		case ins.Code == bpfLDX|bpfW|bpfLEN:
			x = 64
		case ins.Code == bpfLD|bpfIMM:
			a = ins.K
		case ins.Code == bpfLDX|bpfIMM:
			x = ins.K
		case ins.Code == bpfLD|bpfMEM, ins.Code == bpfLDX|bpfMEM, ins.Code == bpfST, ins.Code == bpfSTX:
			if ins.K >= 16 {
				return 0, steps, fmt.Errorf("pc %d: scratch slot %d", pc, ins.K)
			}
			switch ins.Code {
			case bpfLD | bpfMEM:
				a = mem[ins.K]
			case bpfLDX | bpfMEM:
				x = mem[ins.K]
			case bpfST:
				mem[ins.K] = a
			default:
				mem[ins.K] = x
			}
		case ins.Code == bpfMISC|bpfTAX:
			x = a
		case ins.Code == bpfMISC|bpfTXA:
			a = x
		case ins.Code == bpfRET|bpfK:
			return ins.K, steps, nil
		case ins.Code == bpfRET|bpfA:
			return a, steps, nil
		case class == bpfALU:
			switch ins.Code & 0xf0 {
			case 0x00:
				a += src
			case 0x10:
				a -= src
			case 0x20:
				a *= src
			case 0x30, 0x90: // div, mod
				if src == 0 {
					return 0, steps, nil // the kernel's interpreter returns 0 on a division by zero
				}
				if ins.Code&0xf0 == 0x30 {
					a /= src
				} else {
					a %= src
				}
			case 0x40:
				a |= src
			case 0x50:
				a &= src
			case 0x60:
				a <<= src & 31
			case 0x70:
				a >>= src & 31
			case 0x80:
				a = -a
			case 0xa0:
				a ^= src
			default:
				return 0, steps, fmt.Errorf("pc %d: ALU op %#x", pc, ins.Code)
			}
		case class == bpfJMP:
			var jump bool
			switch ins.Code & 0xf0 {
			case bpfJA:
				pc += int(ins.K)
				continue
			case bpfJEQ:
				jump = a == src
			case bpfJGT:
				jump = a > src
			case bpfJGE:
				jump = a >= src
			case bpfJSET:
				jump = a&src != 0
			default:
				return 0, steps, fmt.Errorf("pc %d: jump op %#x", pc, ins.Code)
			}
			if jump {
				pc += int(ins.Jt)
			} else {
				pc += int(ins.Jf)
			}
		default:
			return 0, steps, fmt.Errorf("pc %d: opcode %#x", pc, ins.Code)
		}
	}
	return 0, steps, errors.New("the filter ran past its end")
}

// seccompAction names a filter's return value, from include/uapi/linux/seccomp.h.
func seccompAction(ret uint32) string {
	switch ret & 0xffff0000 {
	case 0x7fff0000:
		return "allow"
	case 0x7ffc0000:
		return "log"
	case 0x7ff00000:
		return "trace"
	case 0x7fc00000:
		return "user_notif"
	case 0x00050000:
		return fmt.Sprintf("errno %d", ret&0xffff)
	case 0x00030000:
		return "trap"
	case 0x80000000:
		return "kill_process"
	case 0x00000000:
		return "kill_thread"
	}
	return fmt.Sprintf("%#x", ret)
}
