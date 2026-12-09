//go:build linux

package shell

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/edunavata/torno/internal/netproxy"
	"github.com/edunavata/torno/internal/protect"
)

// fallbackGoCache is the Go build cache inside /tmp, used when the host cache
// directory cannot be created: it lives as long as /tmp does.
const fallbackGoCache = "/tmp/torno-go-build"

// resolvConf is the resolver file bound back when the network is shared and
// runDir the tmpfs it must live under to need that. Variables so a test can
// point them elsewhere.
var (
	resolvConf = "/etc/resolv.conf"
	runDir     = "/run"
)

// proxyEnv points the clients of the sandbox at the relay. NO_PROXY is empty:
// one inherited from the host must not name destinations to reach directly
// (there is no route anyway, but a clean list keeps the failure the proxy's 403).
var proxyEnv = func() []string {
	u := "http://" + netproxy.RelayAddr
	var env []string
	for _, n := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		env = append(env, n+"="+u)
	}
	return append(env, "NO_PROXY=", "no_proxy=")
}()

// selfExecutable returns the resolved path of the running torno binary, the one
// bound at sandboxExe in proxy mode. A variable so tests can point it at a
// built binary: the test binary does not know the __relay subcommand.
var selfExecutable = func() (string, error) {
	p, err := os.Executable()
	if err == nil {
		p, err = filepath.EvalSymlinks(p)
	}
	if err != nil {
		return "", fmt.Errorf("egress proxy: locate the torno binary: %w", err)
	}
	return p, nil
}

// socketEnv are the variables that name host sockets: stripped inside the sandbox only.
var socketEnv = []string{"DBUS_SESSION_BUS_ADDRESS", "SSH_AUTH_SOCK", "GPG_AGENT_INFO", "XDG_RUNTIME_DIR", "DISPLAY", "WAYLAND_DISPLAY"}

// gitEnv are the repository-location variables git lists with
// `git rev-parse --local-env-vars`: stripped inside the sandbox so a git run
// there points at the directory it was asked about and not at the host
// repository a git hook (pre-push runs make check) left in the environment.
var gitEnv = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_CONFIG",
	"GIT_CONFIG_PARAMETERS",
	"GIT_CONFIG_COUNT",
	"GIT_OBJECT_DIRECTORY",
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_IMPLICIT_WORK_TREE",
	"GIT_GRAFT_FILE",
	"GIT_INDEX_FILE",
	"GIT_NO_REPLACE_OBJECTS",
	"GIT_REPLACE_REF_BASE",
	"GIT_PREFIX",
	"GIT_INTERNAL_SUPER_PREFIX",
	"GIT_SHALLOW_FILE",
	"GIT_COMMON_DIR",
}

// gitEnvPrefixes are the indexed names git builds from GIT_CONFIG_COUNT:
// GIT_CONFIG_KEY_<n> and GIT_CONFIG_VALUE_<n>. Strip works on exact names, so
// the names present in the environment are collected instead of matched.
var gitEnvPrefixes = []string{"GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"}

// gitConfigEnv returns the GIT_CONFIG_KEY_*/GIT_CONFIG_VALUE_* names of the
// environment, which Local.Strip removes by exact name.
func gitConfigEnv() []string {
	var names []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		for _, p := range gitEnvPrefixes {
			if strings.HasPrefix(name, p) {
				names = append(names, name)
				break
			}
		}
	}
	return names
}

// Bwrap runs commands like Local, inside a bubblewrap sandbox: the file system
// is read-only except Root, /run is an empty tmpfs (no host sockets: D-Bus,
// Docker) and /tmp is a private tmpfs per command (or the Scratch directory, see
// below), $HOME is an empty read-only
// tmpfs except Root, the ReadDirs, the Go directories and the git directories
// of a worktree, protected paths under Root stay read-only, and there is no
// network unless Network is set. The Go build cache is a host directory under
// the user cache dir, writable. The socket and the git repository-location
// variables (gitEnv) are stripped.
// With ReadOnlyRoot the root itself is read-only too: the whole file system is
// then read-only except /run and /tmp.
type Bwrap struct {
	Strip        []string // as Local.Strip
	Root         string   // writable directory, normally the working directory
	Network      bool
	ReadDirs     []string // absolute directories that stay readable (read-only) when $HOME is hidden
	GoRoot       string   // resolved GOROOT: its bin directory comes first in PATH
	ReadOnlyRoot bool     // whether the root is read-only

	// Egress, when not nil, is the proxy mode (D-061): the sandbox has its own
	// network namespace and the only way out is the egress proxy in this
	// process, restricted to the destinations Egress allows. It is not Network
	// (the host network): the two are exclusive and Run refuses both.
	Egress *netproxy.Allow

	// Scratch is a host directory bound writable at /tmp, so what one command
	// leaves in /tmp the next one finds. Empty: /tmp is a fresh tmpfs per command.
	Scratch string

	// Denies are the path deny rules of the effective config. The sandbox makes
	// them hold for bash too (T285): a path a Read rule matches is hidden, one
	// an Edit or Write rule matches is read-only, and a new one that an Edit or
	// Write rule matches is removed when the command ends. Nil: none.
	Denies PathDenies
}

// SetGoRoot sets the Go toolchain root whose bin directory must come first in
// PATH inside the sandbox. It lets a caller hand the resolved GOROOT over
// without naming a field that only this sandbox has.
func (b *Bwrap) SetGoRoot(root string) { b.GoRoot = root }

// Run is Local.Run with the command wrapped in bwrap. The result of a proxy
// mode command also names the destinations the egress proxy refused (D-061).
func (b Bwrap) Run(ctx context.Context, c Cmd) (res Result, err error) {
	root, err := filepath.EvalSymlinks(b.Root)
	if err != nil {
		return Result{}, fmt.Errorf("resolve sandbox root: %w", err)
	}
	dir := c.Dir
	if dir == "" {
		dir = root
	} else if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return Result{}, fmt.Errorf("resolve working directory: %w", err)
	}
	if b.Egress != nil && b.Network {
		return Result{}, errors.New("bash sandbox: the egress proxy and the host network are exclusive")
	}
	home, err := bwrapHome()
	if err != nil {
		return Result{}, err
	}
	if err := refuseHomeRoot(root, home); err != nil {
		return Result{}, err
	}
	args := []string{"--die-with-parent", "--new-session", "--unshare-all"}
	// The seccomp program travels in a pipe: bwrap reads it from fd 3, the first
	// of ExtraFiles, until EOF.
	if prog, ok := seccompFor(runtime.GOARCH); ok {
		r, w, err := os.Pipe()
		if err != nil {
			return Result{}, fmt.Errorf("seccomp pipe: %w", err)
		}
		defer r.Close()
		_, err = w.Write(prog) // far below the pipe buffer: never blocks
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return Result{}, fmt.Errorf("write seccomp program: %w", err)
		}
		c.ExtraFiles = []*os.File{r}
		args = append(args, "--seccomp", "3")
	}
	if b.Network {
		args = append(args, "--share-net")
	}
	// The sandbox runs with GOTOOLCHAIN=local, so the go it finds must be the
	// toolchain GOROOT names: the host one may be a stub that refuses a go.mod
	// asking for a newer toolchain.
	hostPath := os.Getenv("PATH")
	path := goBinPath(b.GoRoot, hostPath)
	if path == "" {
		path = hostPath
	}
	cache := hostGoCache()
	// Proxy mode only (T182): a torno-owned module cache, writable, so
	// `go mod download` works through the proxy. Never the user's own cache.
	var modCache string
	if b.Egress != nil {
		modCache = hostModCache()
	}
	fs, err := bwrapArgs(home, root, path, b.ReadDirs, b.Network, cache, modCache, b.Scratch, b.ReadOnlyRoot)
	if err != nil {
		return Result{}, err
	}
	args = append(args, fs...)
	// After the root and its protected paths are mounted: the mounts for what
	// the rules and the protected names guard below the root.
	g, err := scanGuard(ctx, root, b.Denies, b.ReadOnlyRoot)
	if err != nil {
		return Result{}, err
	}
	args = append(args, g.args...)
	argv := []string{"bash", "-c", c.Command}
	if b.Egress != nil {
		exe, err := selfExecutable()
		if err != nil {
			return Result{}, err
		}
		host, sandbox, err := netproxy.NewSocketpair()
		if err != nil {
			return Result{}, fmt.Errorf("egress proxy: %w", err)
		}
		// The sandbox end follows the seccomp program in ExtraFiles (fd 3, when
		// there is a filter), so it is the next descriptor.
		fd := 3 + len(c.ExtraFiles)
		c.ExtraFiles = append(c.ExtraFiles, sandbox)
		pctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		denied := &proxyDenials{}
		srv := netproxy.NewServer(netproxy.NewDialer(*b.Egress))
		srv.OnEvent = denied.event
		// Registered before the cleanup below, so it runs after it: the events
		// are reported by the tunnel goroutines, which the wait below ends.
		defer func() { res.ProxyDenied = denied.entries() }()
		go func() {
			defer close(done)
			if err := netproxy.Receive(pctx, host, srv.Serve); err != nil {
				slog.Warn("egress proxy stopped", "err", err)
			}
		}()
		// However the command ends: end the proxy, wait for its tunnels, then
		// release our copy of the sandbox end. (Closing it right after the start
		// would need a hook in Local.Run; cancel ends Receive all the same.)
		defer func() {
			cancel()
			<-done
			sandbox.Close()
		}()
		var bindArgs []string
		bindArgs, argv = relayArgs(exe, fd, argv)
		args = append(args, bindArgs...)
		c.Env = append(c.Env, proxyEnv...)
	}
	args = append(args, "--chdir", dir, "--")
	args = append(args, argv...)
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	// Runs through Local (bash -c "exec bwrap ..."), so the process group,
	// timeout, output cap and env handling stay in one place.
	c.Command = "exec bwrap " + strings.Join(quoted, " ")
	if cache == "" {
		cache = fallbackGoCache
	}
	c.Env = append([]string{"GOCACHE=" + cache}, c.Env...)
	if modCache != "" {
		c.Env = append([]string{"GOMODCACHE=" + modCache}, c.Env...)
	}
	if path != hostPath {
		c.Env = append(c.Env, "PATH="+path)
	}
	strip := append(append(append([]string(nil), b.Strip...), socketEnv...), gitEnv...)
	strip = append(strip, gitConfigEnv()...)
	// Whatever way the command ends (exit, timeout, cancel), the protected paths
	// it created, and the denied ones, are removed before the caller sees the
	// result.
	before := protectedBefore(root)
	defer func() {
		res.Removed = append(removeCreated(root, before), g.sweep(root, b.ReadOnlyRoot)...)
	}()
	return Local{Strip: strip, Allowlist: true}.Run(ctx, c)
}

// proxyDeniedKept is how many distinct refusals one command reports: the note
// names those and counts the rest.
const proxyDeniedKept = 5

// proxyDenials collects the CONNECT attempts the egress proxy refused for one
// command (D-061), so the bash tool can tell the model what the client's 403
// meant. OnEvent runs in the tunnel goroutines of netproxy.Receive, hence the
// mutex.
type proxyDenials struct {
	mu      sync.Mutex
	seen    map[string]bool
	kept    []string
	omitted int
}

// event reports one event as the netproxy default logger would (setting
// OnEvent replaces it, so the log lines must stay the same) and records a
// refusal, deduplicated, keeping proxyDeniedKept of them.
func (d *proxyDenials) event(ev netproxy.Event) {
	logProxyEvent(ev)
	if ev.Allowed {
		return
	}
	e := net.JoinHostPort(ev.Host, strconv.Itoa(ev.Port)) + ": " + ev.Reason
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen == nil {
		d.seen = make(map[string]bool)
	}
	if d.seen[e] {
		return
	}
	d.seen[e] = true
	if len(d.kept) < proxyDeniedKept {
		d.kept = append(d.kept, e)
		return
	}
	d.omitted++
}

// entries returns the kept refusals, sorted, with the count of the omitted ones
// as the last entry.
func (d *proxyDenials) entries() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.kept) == 0 {
		return nil
	}
	out := append([]string(nil), d.kept...)
	sort.Strings(out)
	if d.omitted > 0 {
		out = append(out, fmt.Sprintf("+%d more", d.omitted))
	}
	return out
}

// logProxyEvent logs one event exactly as netproxy.Server.report does with a
// nil OnEvent: net.allow at DEBUG for a tunnel, net.deny at INFO otherwise. It
// mirrors that reporter, which the proxy mode replaces by setting OnEvent.
func logProxyEvent(ev netproxy.Event) {
	attrs := []slog.Attr{slog.String("host", ev.Host), slog.Int("port", ev.Port), slog.Int("status", ev.Status)}
	if ev.Status == http.StatusOK {
		attrs = append(attrs, slog.Int64("up", ev.Up), slog.Int64("down", ev.Down))
		slog.LogAttrs(context.Background(), slog.LevelDebug, "net.allow", attrs...)
		return
	}
	attrs = append(attrs, slog.String("code", ev.Code), slog.String("reason", ev.Reason))
	if ev.Err != nil {
		attrs = append(attrs, slog.String("error", ev.Err.Error()))
	}
	slog.LogAttrs(context.Background(), slog.LevelInfo, "net.deny", attrs...)
}

// relayArgs returns, for the proxy mode, the bwrap argument that binds the torno
// binary exe read-only at sandboxExe (after the tmpfs over /run), and argv
// wrapped so that the relay, which gets the inherited descriptor fd, runs it.
func relayArgs(exe string, fd int, argv []string) (bind, wrapped []string) {
	return []string{"--ro-bind", exe, sandboxExe}, append([]string{sandboxExe, "__relay", strconv.Itoa(fd)}, argv...)
}

// hostGoCache returns the host directory of the Go build cache,
// <user cache dir>/torno/go-build, created if missing, or "" when it cannot be
// (the sandbox then uses a cache in its private /tmp).
func hostGoCache() string {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return ""
	}
	dir := filepath.Join(base, "torno", "go-build")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	return dir
}

// hostModCache returns the host directory of the module cache of the proxy
// mode, <user cache dir>/torno/gomod, created 0700 if missing, or "" when it
// cannot be (the modules then stay read-only, as without the proxy).
func hostModCache() string {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return ""
	}
	dir := filepath.Join(base, "torno", "gomod")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	return dir
}

// goBinPath returns path with the bin directory of goRoot prepended, so the
// sandbox runs the toolchain GOROOT names and not a go binary found earlier in
// the inherited PATH. It returns "" when goRoot is empty, has no bin directory,
// or that directory is already first.
func goBinPath(goRoot, path string) string {
	if goRoot == "" {
		return ""
	}
	bin := filepath.Join(goRoot, "bin")
	if fi, err := os.Stat(bin); err != nil || !fi.IsDir() {
		return ""
	}
	if first, _, _ := strings.Cut(path, string(filepath.ListSeparator)); first == bin {
		return ""
	}
	if path == "" {
		return bin
	}
	return bin + string(filepath.ListSeparator) + path
}

// bwrapHome returns the resolved $HOME the sandbox masks with a tmpfs, or ""
// when it does not exist (the mask and the extra directories are skipped then).
// An empty, relative or "/" home is an error: without a home to hide the
// sandbox does not run and the user must set sandbox = "off".
func bwrapHome() (string, error) {
	h, err := os.UserHomeDir()
	if err != nil || h == "" || !filepath.IsAbs(h) || filepath.Clean(h) == string(filepath.Separator) {
		return "", errors.New(`no usable home directory for the bash sandbox; set sandbox = "off" in ~/.config/torno/config.toml to run unsandboxed`)
	}
	real, err := filepath.EvalSymlinks(h)
	if err != nil {
		return "", nil // does not exist: skip the mask and the extra directories
	}
	return real, nil
}

// InSandbox reports whether this process is already confined as the torno
// sandbox confines it, where a second bwrap cannot be created. It reads the
// kernel's view and trusts no environment variable, so it works with any build
// of torno that made the sandbox and cannot be forged by exporting a name: the
// process must be in a user namespace other than the initial one and its root
// file system must be mounted read-only (bwrap --ro-bind / /). A host process
// has neither.
func InSandbox() bool {
	data, _ := os.ReadFile("/proc/self/uid_map")
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return false
	}
	return inSandbox(string(data), st.Flags&stRdonly != 0)
}

// stRdonly is the statfs flag of a read-only mount (ST_RDONLY).
const stRdonly = 1

// inSandbox is InSandbox for the content of /proc/self/uid_map and whether
// the root mount is read-only. An unreadable map is not a sandbox.
func inSandbox(uidMap string, rootReadOnly bool) bool {
	f := strings.Fields(uidMap)
	initial := len(f) == 3 && f[0] == "0" && f[1] == "0" && f[2] == "4294967295"
	return rootReadOnly && len(f) >= 3 && !initial
}

// CheckRoot refuses a sandbox root that is $HOME or contains it ("/" included):
// there the home cannot be hidden, because the writable root is mounted over
// it. Callers use it to stop before a run; Bwrap.Run applies it too.
func CheckRoot(root string) error {
	home, err := bwrapHome()
	if err != nil {
		return err
	}
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		r = filepath.Clean(root) // does not exist: Run reports that
	}
	return refuseHomeRoot(r, home)
}

// refuseHomeRoot is CheckRoot for a resolved root and home. A home that does
// not exist ("") has nothing to protect.
func refuseHomeRoot(root, home string) error {
	if home == "" || !within(root, home) {
		return nil
	}
	return fmt.Errorf("the working directory %s is your home directory or contains it, so the bash sandbox cannot keep the rest of your home (~/.ssh, ~/.bashrc, ...) out of reach: "+
		"run torno from a project directory inside it, or set sandbox = \"off\" in ~/.config/torno/config.toml to run unsandboxed", root)
}

// bwrapArgs returns the file system arguments of the sandbox: the whole host
// read-only, /dev and /proc, an empty tmpfs over /run (and /var/run when it is
// a real directory), a private tmpfs over /tmp (or, with scratch, that host
// directory bound writable there), and, when home is a usable
// directory, an empty read-only tmpfs over home with root, the extra read-only
// directories and the protected paths re-exposed. Every bind whose destination
// is under /run, /tmp or home comes after the tmpfs it lands in, so bwrap
// creates its mount point inside it. home is the resolved $HOME ("" disables
// the mask), root the resolved writable root, path the PATH value and readDirs
// the extra read-only directories. With network, the file /etc/resolv.conf
// resolves to is bound back when it lives under /run. goCache, when not empty,
// is the host Go build cache directory, bound writable at its own path, and
// modCache, when not empty, the torno-owned module cache of the proxy mode.
// readOnlyRoot binds root read-only instead of writable. scratch is bound where
// the tmpfs would be, so the binds under /tmp below it (the working directory,
// an --add-dir) still land on top of it: bwrap creates their mount points as
// empty directories inside scratch on the host, which hurt nothing and are
// removed with it.
func bwrapArgs(home, root, path string, readDirs []string, network bool, goCache, modCache, scratch string, readOnlyRoot bool) ([]string, error) {
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/run"}
	if fi, err := os.Lstat("/var/run"); err == nil && fi.IsDir() {
		args = append(args, "--tmpfs", "/var/run")
	}
	if network {
		if target, err := filepath.EvalSymlinks(resolvConf); err == nil && within(runDir, target) {
			args = append(args, "--ro-bind", target, target)
		}
	}
	if scratch != "" {
		args = append(args, "--bind", scratch, "/tmp")
	} else {
		args = append(args, "--tmpfs", "/tmp")
	}
	mask := home != "" && home != root
	if mask {
		if fi, err := os.Lstat(home); err != nil || !fi.IsDir() {
			mask = false
		}
	}
	if mask {
		args = append(args, "--tmpfs", home)
	} else {
		home = ""
	}
	binds, err := extraDirs(home, root, path, readDirs)
	if err != nil {
		return nil, err
	}
	for _, b := range binds {
		args = append(args, "--ro-bind", b.src, b.dest)
	}
	if readOnlyRoot {
		args = append(args, "--ro-bind", root, root)
	} else {
		args = append(args, "--bind", root, root)
	}
	for _, p := range protect.Paths {
		p = filepath.Join(root, p)
		if _, err := os.Lstat(p); err == nil {
			args = append(args, "--ro-bind", p, p)
		}
	}
	// A cache inside root needs no bind of its own: it follows root. With
	// readOnlyRoot it stays read-only (Run still points GOCACHE there), as the
	// fallback cache under /tmp only applies when Run finds no host cache.
	if goCache != "" && !within(root, goCache) {
		args = append(args, "--bind", goCache, goCache)
	}
	if modCache != "" {
		args = append(args, "--bind", modCache, modCache)
	}
	if mask {
		// Last: bwrap creates the mount points of the binds above inside the
		// tmpfs, which must stay writable until then.
		args = append(args, "--remount-ro", home)
	}
	return args, nil
}

// bind is one read-only bind mount: src mounted at dest.
type bind struct {
	src  string
	dest string
}

// extraDirs returns the read-only binds that re-expose part of a masked home:
// the readDirs, the PATH entries and the git directories of root, resolved,
// deduplicated and sorted, keeping only the entries under home (when not "")
// or under /tmp, and outside root (the others are already visible or already
// writable).
func extraDirs(home, root, path string, readDirs []string) ([]bind, error) {
	var entries []string
	for _, d := range readDirs {
		if !filepath.IsAbs(d) {
			return nil, fmt.Errorf("bwrap read directory %q is not absolute", d)
		}
		entries = append(entries, d)
	}
	entries = append(entries, filepath.SplitList(path)...)
	entries = append(entries, gitDirs(root)...)

	seen := make(map[string]bool)
	var out []bind
	for _, e := range entries {
		if e == "" || !filepath.IsAbs(e) {
			continue
		}
		dest := filepath.Clean(e)
		src, err := filepath.EvalSymlinks(dest)
		if err != nil {
			continue
		}
		if !(within(home, src) && src != home || within("/tmp", src) && src != "/tmp") || within(root, src) {
			continue
		}
		key := src + "\x00" + dest
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, bind{src: src, dest: dest})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].dest < out[j].dest })
	return out, nil
}

// gitDirs returns the git directory root is a worktree of, and its common
// directory when it has one: reading a worktree needs both. root/.git must be
// the regular file a worktree has; a normal repository returns nothing.
func gitDirs(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil {
		return nil
	}
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, "gitdir:") {
		return nil
	}
	p := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
	if p == "" {
		return nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	dirs := []string{p}
	if data, err := os.ReadFile(filepath.Join(p, "commondir")); err == nil {
		if c := strings.TrimSpace(string(data)); c != "" {
			if !filepath.IsAbs(c) {
				c = filepath.Join(p, c)
			}
			dirs = append(dirs, c)
		}
	}
	return dirs
}

// within reports whether path is inside root: a filepath.Rel that does not
// start with "..", never a string prefix.
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// BwrapUsable reports whether bwrap can run the sandbox here.
func BwrapUsable(ctx context.Context) error {
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return errors.New("bwrap (bubblewrap) not found in PATH")
	}
	out, err := exec.CommandContext(ctx, path, "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-all", "--new-session", "--", "true").CombinedOutput()
	if err != nil {
		return fmt.Errorf("bwrap cannot create the sandbox (user namespaces restricted?): %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
