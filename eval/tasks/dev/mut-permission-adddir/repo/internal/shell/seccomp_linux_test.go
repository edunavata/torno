//go:build linux

package shell

import (
	"encoding/binary"
	"testing"
)

const (
	retAllow = 0x7fff0000
	retKill  = 0x80000000
	retEPERM = 0x00050000 | 1
	retNOSYS = 0x00050000 | 38
)

type testInsn struct {
	code   uint16
	jt, jf uint8
	k      uint32
}

func decodeProg(t *testing.T, b []byte) []testInsn {
	t.Helper()
	if len(b) == 0 || len(b)%8 != 0 || len(b)/8 > 4096 {
		t.Fatalf("bad program size %d", len(b))
	}
	var p []testInsn
	for i := 0; i < len(b); i += 8 {
		p = append(p, testInsn{binary.NativeEndian.Uint16(b[i:]), b[i+2], b[i+3], binary.NativeEndian.Uint32(b[i+4:])})
	}
	return p
}

// runBPF interprets the subset of classic BPF the filter uses (ld abs, jeq,
// jset, ret) against a fake seccomp_data: nr at 0, arch at 4, args from 16.
func runBPF(t *testing.T, p []testInsn, arch, nr uint32, args [6]uint64) uint32 {
	t.Helper()
	data := make([]byte, 64)
	binary.NativeEndian.PutUint32(data[0:], nr)
	binary.NativeEndian.PutUint32(data[4:], arch)
	for i, a := range args {
		binary.NativeEndian.PutUint64(data[16+8*i:], a)
	}
	var a uint32
	for pc := 0; pc < len(p); pc++ {
		in := p[pc]
		switch in.code {
		case 0x20: // ld w abs
			a = binary.NativeEndian.Uint32(data[in.k:])
		case 0x15: // jeq k
			if a == in.k {
				pc += int(in.jt)
			} else {
				pc += int(in.jf)
			}
		case 0x45: // jset k
			if a&in.k != 0 {
				pc += int(in.jt)
			} else {
				pc += int(in.jf)
			}
		case 0x06: // ret k
			return in.k
		default:
			t.Fatalf("unexpected opcode %#x at %d", in.code, pc)
		}
	}
	t.Fatal("program fell off the end")
	return 0
}

// The numbers are typed again here from the kernel tables (x86-64:
// arch/x86/entry/syscalls/syscall_64.tbl; arm64: include/uapi/asm-generic/unistd.h)
// so a wrong constant in seccomp_linux.go fails.
func TestSeccompProgram(t *testing.T) {
	type sc struct {
		name string
		nr   uint32
	}
	tests := []struct {
		goarch       string
		audit        uint32
		deny         []sc // unconditional EPERM
		socket, pair uint32
		clone        uint32
		clone3       uint32
		other        uint32 // an ordinary syscall (write)
		x32          bool
	}{
		{"amd64", 0xC000003E, []sc{{"io_uring_setup", 425}, {"io_uring_enter", 426}, {"io_uring_register", 427}, {"unshare", 272}, {"setns", 308}, {"mount", 165}, {"umount2", 166}, {"pivot_root", 155}}, 41, 53, 56, 435, 1, true},
		{"arm64", 0xC00000B7, []sc{{"io_uring_setup", 425}, {"io_uring_enter", 426}, {"io_uring_register", 427}, {"unshare", 97}, {"setns", 268}, {"mount", 40}, {"umount2", 39}, {"pivot_root", 41}}, 198, 199, 220, 435, 64, false},
	}
	for _, tt := range tests {
		t.Run(tt.goarch, func(t *testing.T) {
			raw, ok := seccompProgram(tt.goarch)
			if !ok {
				t.Fatal("arch not supported")
			}
			p := decodeProg(t, raw)
			// The arch check is first: a load of offset 4, then a compare.
			if p[0].code != 0x20 || p[0].k != 4 || p[1].code != 0x15 || p[1].k != tt.audit {
				t.Fatalf("program does not start with the arch check: %+v %+v", p[0], p[1])
			}
			run := func(arch, nr uint32, a0 uint64) uint32 { return runBPF(t, p, arch, nr, [6]uint64{a0}) }

			if got := run(0x40000003, tt.other, 0); got != retKill { // AUDIT_ARCH_I386
				t.Errorf("foreign arch = %#x, want kill", got)
			}
			if got := run(tt.audit, tt.other, 0); got != retAllow {
				t.Errorf("write = %#x, want allow", got)
			}
			for _, d := range tt.deny {
				if got := run(tt.audit, d.nr, 0); got != retEPERM {
					t.Errorf("%s = %#x, want EPERM", d.name, got)
				}
			}
			if got := run(tt.audit, tt.clone3, 0); got != retNOSYS {
				t.Errorf("clone3 = %#x, want ENOSYS", got)
			}
			// x32 ABI: the same number with __X32_SYSCALL_BIT must not reach the allow.
			if got := run(tt.audit, 0x40000000|tt.other, 0); tt.x32 && got != retEPERM || !tt.x32 && got != retAllow {
				t.Errorf("x32 write = %#x (x32=%v)", got, tt.x32)
			}
			for _, nr := range []uint32{tt.socket, tt.pair} {
				for _, c := range []struct {
					domain uint64
					want   uint32
				}{
					{1, retEPERM},         // AF_UNIX
					{1 | 1<<32, retEPERM}, // the kernel reads an int: high bits are ignored
					{2, retAllow},         // AF_INET
					{10, retAllow},        // AF_INET6
					{16, retAllow},        // AF_NETLINK
				} {
					if got := run(tt.audit, nr, c.domain); got != c.want {
						t.Errorf("syscall %d domain %#x = %#x, want %#x", nr, c.domain, got, c.want)
					}
				}
			}
			// clone: any CLONE_NEW* flag is denied, plain thread and fork flags are not.
			for _, c := range []struct {
				name  string
				flags uint64
				want  uint32
			}{
				{"fork", 0x01200011, retAllow}, // CLONE_CHILD_SETTID|CLONE_CHILD_CLEARTID|SIGCHLD
				{"thread", 0x003d0f00, retAllow},
				{"NEWNS", 0x00020000, retEPERM},
				{"NEWCGROUP", 0x02000000, retEPERM},
				{"NEWUTS", 0x04000000, retEPERM},
				{"NEWIPC", 0x08000000, retEPERM},
				{"NEWUSER", 0x10000000, retEPERM},
				{"NEWPID", 0x20000000, retEPERM},
				{"NEWNET", 0x40000000, retEPERM},
				{"NEWUSER with fork", 0x10000000 | 0x11, retEPERM},
			} {
				if got := run(tt.audit, tt.clone, c.flags); got != c.want {
					t.Errorf("clone %s = %#x, want %#x", c.name, got, c.want)
				}
			}
		})
	}
}

func TestSeccompProgramUnsupported(t *testing.T) {
	for _, a := range []string{"386", "riscv64", "s390x", ""} {
		if raw, ok := seccompProgram(a); ok || raw != nil {
			t.Errorf("%q: got a program", a)
		}
	}
}
