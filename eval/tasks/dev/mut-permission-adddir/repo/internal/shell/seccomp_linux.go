//go:build linux

package shell

import (
	"encoding/binary"
	"log/slog"
	"sync"
)

// The seccomp filter every sandboxed command runs under (D-031, T120): code the
// model runs cannot open unix sockets (host services reached through abstract
// or path sockets), use io_uring, or create namespaces and mounts. It is a
// classic BPF program generated here and handed to bwrap with --seccomp; bwrap
// sets PR_SET_NO_NEW_PRIVS itself before it installs the filter, so the
// sandboxed process cannot undo it.

// Return values (include/uapi/linux/seccomp.h).
const (
	seccompRetKillProcess = 0x80000000
	seccompRetAllow       = 0x7fff0000
	seccompRetErrno       = 0x00050000 // | errno
	errnoEPERM            = 1
	errnoENOSYS           = 38
)

// Classic BPF opcodes (include/uapi/linux/bpf_common.h) and seccomp_data offsets
// (include/uapi/linux/seccomp.h): nr at 0, arch at 4, args[i] at 16+8*i. The
// arguments are read as their low 32-bit word (little-endian, both supported
// architectures): socket's domain is an int and clone's flags are cut to 32
// bits by the kernel, so bits above that must not matter.
const (
	bpfLdAbs = 0x20 // BPF_LD|BPF_W|BPF_ABS
	bpfJeq   = 0x15 // BPF_JMP|BPF_JEQ|BPF_K
	bpfJset  = 0x45 // BPF_JMP|BPF_JSET|BPF_K
	bpfRet   = 0x06 // BPF_RET|BPF_K

	offNr   = 0
	offArch = 4
	offArg0 = 16
)

const (
	afUnix        = 1
	x32SyscallBit = 0x40000000 // __X32_SYSCALL_BIT: x86-64 syscalls with it set use the x32 ABI
	// cloneNewMask is every CLONE_NEW* flag clone(2) accepts (include/uapi/linux/sched.h):
	// NEWNS, NEWCGROUP, NEWUTS, NEWIPC, NEWUSER, NEWPID, NEWNET. CLONE_NEWTIME (0x80)
	// is left out: clone(2) reads those bits as the exit signal and refuses it.
	cloneNewMask = 0x00020000 | 0x02000000 | 0x04000000 | 0x08000000 | 0x10000000 | 0x20000000 | 0x40000000
)

// seccompArch holds the syscall numbers of one architecture. Sources: x86-64
// arch/x86/entry/syscalls/syscall_64.tbl, arm64 include/uapi/asm-generic/unistd.h
// (the numbers are stable kernel ABI).
type seccompArch struct {
	audit uint32 // AUDIT_ARCH_*: EM_* | __AUDIT_ARCH_64BIT | __AUDIT_ARCH_LE
	x32   bool   // reject the x32 ABI

	socket, socketpair, clone, clone3 uint32
	deny                              []uint32 // always EPERM
}

var seccompArchs = map[string]seccompArch{
	"amd64": {
		audit: 0xC000003E, x32: true,
		socket: 41, socketpair: 53, clone: 56, clone3: 435,
		// unshare, setns, mount, umount2, pivot_root, io_uring_setup/enter/register
		deny: []uint32{272, 308, 165, 166, 155, 425, 426, 427},
	},
	"arm64": {
		audit:  0xC00000B7,
		socket: 198, socketpair: 199, clone: 220, clone3: 435,
		deny: []uint32{97, 268, 40, 39, 41, 425, 426, 427},
	},
}

// seccompProgram returns the filter for goarch as raw sock_filter structs, or
// false when the architecture has no filter. A foreign architecture is killed,
// so the 32-bit compat ABI of an x86-64 kernel cannot bypass the numbers below;
// on x86-64 every syscall with __X32_SYSCALL_BIT is refused for the same reason.
func seccompProgram(goarch string) ([]byte, bool) {
	a, ok := seccompArchs[goarch]
	if !ok {
		return nil, false
	}
	var p []byte
	ins := func(code uint16, jt, jf uint8, k uint32) {
		p = binary.NativeEndian.AppendUint16(p, code)
		p = append(p, jt, jf)
		p = binary.NativeEndian.AppendUint32(p, k)
	}
	ret := func(v uint32) { ins(bpfRet, 0, 0, v) }
	errno := func(e uint32) uint32 { return seccompRetErrno | e }

	ins(bpfLdAbs, 0, 0, offArch)
	ins(bpfJeq, 1, 0, a.audit)
	ret(seccompRetKillProcess)
	ins(bpfLdAbs, 0, 0, offNr)
	if a.x32 {
		ins(bpfJset, 0, 1, x32SyscallBit)
		ret(errno(errnoEPERM))
	}
	for _, nr := range a.deny {
		ins(bpfJeq, 0, 1, nr)
		ret(errno(errnoEPERM))
	}
	// clone3 keeps its flags behind a pointer, so it cannot be inspected: ENOSYS
	// makes libc fall back to clone.
	ins(bpfJeq, 0, 1, a.clone3)
	ret(errno(errnoENOSYS))
	// Argument rules. Each reloads nr, since the previous one overwrote A.
	for _, nr := range []uint32{a.socket, a.socketpair} {
		ins(bpfLdAbs, 0, 0, offNr)
		ins(bpfJeq, 0, 3, nr)
		ins(bpfLdAbs, 0, 0, offArg0)
		ins(bpfJeq, 0, 1, afUnix)
		ret(errno(errnoEPERM))
	}
	ins(bpfLdAbs, 0, 0, offNr)
	ins(bpfJeq, 0, 3, a.clone)
	ins(bpfLdAbs, 0, 0, offArg0)
	ins(bpfJset, 0, 1, cloneNewMask)
	ret(errno(errnoEPERM))
	ret(seccompRetAllow)
	return p, true
}

var warnNoSeccomp sync.Once

// seccompFor returns the filter for the running architecture. Without one the
// sandbox still runs, without seccomp, and one warning says so.
func seccompFor(goarch string) ([]byte, bool) {
	p, ok := seccompProgram(goarch)
	if !ok {
		warnNoSeccomp.Do(func() {
			slog.Warn("bash sandbox: no seccomp filter for this architecture; unix sockets, io_uring and namespaces are not blocked", "goarch", goarch)
		})
	}
	return p, ok
}
