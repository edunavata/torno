# Network egress proxy for the bash sandbox (T174, design only)

Status: proposal, no code. Input: D-060 (Edu): bash may be auto-allowed with network only through an egress proxy with a domain allowlist (default deny, user config only, the project layer may only narrow it, D-043). The sandbox gets its own network namespace; traffic leaves through a proxy inside torno's process; the proxy refuses loopback, link-local (169.254.169.254 too), multicast and the host's own addresses unless an IP literal is explicitly allowed. Standard library only.

## 1. The hard problem

- Today every sandboxed command runs `bwrap --unshare-all` (so its own netns with only `lo` up) under the seccomp filter of D-058, which makes `socket(AF_UNIX)` fail with EPERM (`internal/shell/seccomp_linux.go`).
- The sandbox-runtime recipe (socat in the sandbox connects to a unix socket bind-mounted from the host) needs `AF_UNIX`. So the sandbox needs some way to reach the host without a unix socket it can create.
- Without a route, nothing reaches the host: no veth/TAP/slirp (they need CAP_NET_ADMIN, and `setns(CLONE_NEWNET)` from torno needs CAP_SYS_ADMIN in its own user namespace), and no host TCP port (the netns has no route to it).

## 2. Options

### (1) Relay in the sandbox before the filter (rejected)

- bwrap runs without `--seccomp`; a hidden `torno` subcommand starts a TCP-to-unix relay, then starts the command in a child that installs the filter itself: `prctl(PR_SET_NO_NEW_PRIVS)` + `seccomp(SECCOMP_SET_MODE_FILTER, TSYNC)` with raw `syscall.Syscall`, then `execve`.
- Go feasibility: possible but awkward. Go cannot run code between fork and exec (`os/exec` has no hook), so the child needs a second re-exec (`torno __filter-exec cmd`) that installs the filter and calls `syscall.Exec`. TSYNC is needed because the Go runtime has several threads; `LockOSThread` alone is not enough. All the code for installing the filter is new and runs in the sandbox's trust boundary.
- The weak point is security: the relay is a same-uid process in the same pid namespace that is NOT filtered (it needs AF_UNIX). With `kernel.yama.ptrace_scope=0` (this machine, Fedora) the command can `ptrace` it or write `/proc/<pid>/mem` and run `unshare`, `io_uring` and `socket(AF_UNIX)` through it, which voids D-058. It would need `PR_SET_DUMPABLE=0` and a test per kernel setting; any gap is a silent escape.
- Lifetime is fine: the relay is a child of bwrap's pid 1; when the command ends the pid namespace dies (verified below). If the command kills the relay, the network just stops (fails closed).

### (2) Allow AF_UNIX in the filter when the netns is unshared (rejected)

- Abstract sockets are per-netns, so the host's (`@/tmp/.X11-unix/X0`) are unreachable. Path sockets are not: they resolve in the mount namespace and a read-only bind does not stop `connect()` (D-031).
- Still reachable with today's mounts (whole `/` read-only, `/run` and `/var/run` tmpfs, `$HOME` masked, `/tmp` scratch): every socket file outside `/run`, `/tmp` and `$HOME`. Examples: `/var/lib/snapd/*`, `/var/lib/libvirt/*`, `/nix/var/nix/daemon-socket/socket` (build daemon, root-equivalent), `/var/snap/*`, `/mnt`, `/media`, `/srv`, `/opt`. Plus the working directory and anything re-exposed under `$HOME` (PATH entries, GOMODCACHE, git dirs): a socket there (git fsmonitor, language servers, tool daemons) is reachable.
- The set is open-ended and varies per machine. D-031 already rejected "a per-socket deny list: it fails open on the next socket". seccomp cannot inspect the `sockaddr` pointer, so the filter cannot say "only this path". Landlock `RESOLVE_UNIX` could, but only on new kernels and with a new in-sandbox installer.
- It also hands the model's code a free `socketpair`/`AF_UNIX` surface that D-058 closed on purpose. Rejected: it trades a verified guarantee for convenience.

### (3) One inherited, anonymous socketpair that carries file descriptors (recommended)

- Per-connection pre-connected fds from host to sandbox are not possible: an fd only enters a process at exec, or over an existing unix connection, and the sandbox cannot make one.
- The other direction works. torno creates ONE `socketpair(AF_UNIX)` per command before starting bwrap and passes one end as an inherited fd (`Cmd.ExtraFiles`, fd 4; fd 3 stays the seccomp program). The filter denies creating sockets, not using an inherited one: `sendmsg`/`recvmsg` with `SCM_RIGHTS` are allowed.
- Inside the sandbox a small relay listens on `127.0.0.1:3128` (TCP, allowed). It does `accept()`, sends the accepted socket fd to the host over fd 4 and closes its copy. The host now owns the TCP connection that lives in the sandbox netns, reads the HTTP `CONNECT host:port` line from it, applies the policy, dials out from the host and pipes bytes. The relay never sees the destination or any policy.
- The relay needs no AF_UNIX syscall, so it runs under the same filter as the command. No unfiltered process exists, no filter installer in Go, nothing new for ptrace to attack.
- Prototype (throwaway Go program outside the repo, bwrap 0.12.0, Go 1.27.4, the real D-058 BPF program, `--unshare-all`):
  - the helper (a Go binary re-exec'd from `/run/h`, bound read-only) found fd 4 inherited, listened on `127.0.0.1:3128` (`lo` is up in the new netns), sent the accepted fd, and the host read the request and wrote a reply through it;
  - `socket(AF_UNIX)` in the command still failed with EPERM, and the netns still had only `lo`;
  - `kill -9 $PPID` (the helper) ended the whole sandbox with exit 137: network gone, command gone, nothing left running;
  - a background `sleep 100 &` did not outlive the sandbox (pid namespace).
- It relies on bwrap not closing inherited fds above 2 (true for 0.12.0, and already true for `--seccomp 3`). A regression test inside the sandbox covers it.

### (3b) Other stdlib-only ideas (rejected)

- Host listens on TCP loopback: the netns has no route to it. `--share-net` brings back the host loopback services and the metadata IP.
- `pidfd_getfd`/`/proc/<pid>/fd` from the host: works only because of ptrace rules, depends on yama and dumpable, and still needs a signalling channel. The inherited socketpair is that channel, without the ptrace dependency.
- The command writes requests to a FIFO or file in `/tmp` that the host polls: no fd passing, so the host would have to proxy a byte stream through files. Latency and ordering bugs for no gain.

## 3. Recommendation

Option (3): policy and dialing in the host process (`internal/netproxy`), a dumb relay in the sandbox that only forwards accepted TCP fds over one inherited, anonymous socketpair.

Security argument:
- The enforcement point is the host, in-band: the destination is the `CONNECT` line on the connection. The sandbox side is an untrusted conduit with the same filter, uid and mounts as the command; owning it gives nothing the command does not already have.
- D-058 is unchanged: AF_UNIX creation, io_uring, namespaces and mount stay denied for every process in the sandbox. The only unix socket is anonymous (no path, no abstract name), created and held by torno.
- No route out: the netns has only `lo`. No resolver is reachable, so there is no DNS side channel; the proxy resolves.
- The host treats every received fd as hostile: `ReadMsgUnix` (already `MSG_CMSG_CLOEXEC`), at most 4 fds per message and the rest closed, `net.FileConn` (rejects non-sockets), then `SO_DOMAIN` in {INET, INET6} and `SO_TYPE` = STREAM or close it. A command that holds fd 4 and sends junk can only make torno read bytes from a socket in its own netns.
- Resource caps: 64 live connections per command and 256 per session (excess closed with a 503), 10 s to send the `CONNECT` line, 8 KiB header limit, every tunnel ends when the command ends (context cancel closes it).
- Failure modes are closed: relay killed, listener port taken, fd 4 closed, proxy not running: the command has no network.
- Residual risk, to state in the docs: an allowed domain is a channel for anything the sandbox can read (the host file system is readable except `$HOME`, D-028), including to attacker-controlled content on the same domain (a gist, a release upload). The allowlist is the trust boundary, not a confidentiality control. Domain fronting inside TLS (SNI or Host different from the `CONNECT` host) is not detectable without MITM and is out of scope.

## 4. Proxy semantics

HTTP proxy, `CONNECT` only (HTTPS) first.
- `CONNECT host:port` is the whole protocol: the tunnel is opaque, the proxy does not parse or rewrite HTTP, so there is no request smuggling or Host/URL mismatch surface. Anything else gets `405` with a short text.
- Plain `http://` forwarding (absolute-URI requests, keep-alive, hop-by-hop headers) is a second step (P8): more parsing, rarely needed (package registries are HTTPS).
- SOCKS5 is not needed first. Git over ssh needs the ssh binary, keys and an agent, all of which the sandbox hides (`$HOME` masked, `SSH_AUTH_SOCK` stripped), and ssh does not read `HTTP(S)_PROXY` anyway. SOCKS5 would help raw TCP clients (psql, redis-cli): out of scope, they fail closed. Recommend https-only; revisit on a real need.
- Policy per `CONNECT`: normalise the host (lowercase, strip the trailing dot, punycode only, reject userinfo, `%`, spaces); match the allowlist by exact host or `*.suffix` (never a bare suffix, `*.github.com` does not match `github.com`); default port 443 unless the entry says `host:port`.
- Address check, done once on the resolved IPs and again in `net.Dialer.ControlContext` on the address actually dialed (no check-then-resolve gap, rebinding or CNAME tricks cannot swap it): deny loopback, link-local (169.254.0.0/16, fe80::/10, so the metadata IP), multicast, unspecified, IPv4-mapped forms of those, and every address of the host's interfaces (read at dial time, not at start: VPNs and docker bridges change). If ANY resolved address is denied, deny the host (a mixed answer is how rebinding starts). An explicitly allowed IP literal (`203.0.113.7`) is the only way past this check.
- Private ranges (RFC 1918, CGNAT 100.64/10, ULA fc00::/7) are not in D-060's list: question Q4.
- Denial reply: `403 Forbidden` with a one-line body `torno: egress to <host:port> denied (not in network_allow)`. Clients show `CONNECT tunnel failed, response 403` (curl), `Forbidden` (Go), `ProxyError` (pip), so the model sees it and the host name.
- Upstream proxy: dial directly. The host's own `HTTPS_PROXY` is not used (Q8).

DNS: none inside the sandbox. `/etc/resolv.conf` stays as the host's but its nameserver (127.0.0.53 or a LAN address) is unreachable from the netns, so direct lookups fail at once. Proxy-aware clients send the hostname in `CONNECT`, which the proxy resolves with the host resolver.

## 5. What tools do with the proxy variables

The sandbox gets `HTTP_PROXY`, `HTTPS_PROXY`, `http_proxy`, `https_proxy` = `http://127.0.0.1:3128` and `NO_PROXY`/`no_proxy` = `localhost,127.0.0.1,::1` (tests that serve on the sandbox's private loopback keep working, and no longer collide with host ports). They are set after `Local.environ` stripping and overwrite inherited ones (a host-side proxy variable is never seen inside).
- curl: honours `https_proxy`/`HTTPS_PROXY`, and lowercase `http_proxy` only, so both cases are set. Works.
- go: `net/http` honours them (`ProxyFromEnvironment`), so `go get` and `go mod download` reach `proxy.golang.org` (sumdb goes through the proxy). Caveat: GOMODCACHE is bound read-only (`internal/shell/godirs.go`), so downloads into it fail with EROFS whatever the network does; a writable module cache is a separate question (Q9). `GOPROXY=direct` or VCS fetches use git.
- git over https: libcurl, honours the variables. `http.proxy` in a repo config pointing elsewhere can only fail (no route). git over ssh: fails closed (no route, no keys).
- pip, `requests`, npm 7+ and cargo: honour the variables. Works with the right domains in the list (pypi.org and files.pythonhosted.org, registry.npmjs.org, index.crates.io and static.crates.io).
- Fail closed (no route, no DNS, immediate error): Node's built-in `fetch` and `http` (ignore the variables unless `NODE_USE_ENV_PROXY=1`), JVM clients (need `-Dhttps.proxyHost`), anything raw TCP or UDP (psql, ssh, nc, QUIC, NTP, DNS). None leaks, all just fail. The T132 note can say "this client does not use the proxy".

## 6. Proposed user-config keys (QUESTION for Edu: the format is his decision)

Proposal, flat keys like `sandbox_network`:
```toml
# user layer only. Empty (default): no network, as today.
network_allow = ["github.com", "*.githubusercontent.com", "proxy.golang.org", "203.0.113.7:8443"]
```
- No default domains. Suggested list for the docs only (not defaults): the registries in section 5, github.com. Each allowed domain is an exfiltration channel (section 3).
- Entry forms: `host`, `*.suffix`, `host:port`, IPv4/IPv6 literal (with optional `:port`). Port defaults to 443. No bare `*`, no scheme, no path: a load error.
- Project layer (`.torno/config.toml`): `network_allow` is accepted and ANDed with the user list (a request must match both). `network_allow = []` there turns the network off; entries the user list does not allow add nothing. If the user list is empty the project key does nothing. `checkProject` must reject nothing new, but must not merge the two lists by union.
- `sandbox_network = true` keeps its meaning (full host network, `ask` rules, D-030). Setting it together with a non-empty `network_allow` is a load error (ambiguous), proposal.
- Limits stay constants (connections, timeouts), not keys.
- Docs touched: `config.example.toml`, README, `docs/cli-contract.md` (stable keys), architecture.

## 7. Visibility

- Session log (slog JSONL under the state dir, not the session file): one record per decision, `net.deny` at WARN with `host`, `port`, `reason` (`not_allowed`, `bad_address`, `bad_port`, `bad_request`, `limit`), `net.allow` at DEBUG with `host`, `port`, resolved IP and bytes at close. Never the full request, never credentials. No contract change.
- To the model: the `403` body (above), and the bash tool appends one T132-style note when a command fails and the proxy recorded a denial during it: `network: example.com:443 is not in network_allow (user config); do not look for another route`. It is tool_result text, so stream-json shows it with no contract change.
- Not proposed: a `net_denied` stream-json event or a `num_net_denials` field. Types and fields are additive (`docs/cli-contract.md`), but it is a contract change and an evaluation-metrics change: Q6.

## 8. Permission and docs changes

- `wireSandbox` (`cmd/torno/main.go`) returns `sandboxed = !sandboxNetwork`. New rule: sandboxed means no direct network: the netns is unshared and, if there is a proxy, only the proxy leads out. `sandbox_network = true` stays the only non-sandboxed case. `SandboxInfo` (T132 note) gets the allowed domains.
- `plan`: no proxy (the D-030 table says no network, and plan is read-only: a POST to an allowed domain is a side effect). `ask` and `edit`: proxy on. Under `ask` bash still asks first; the proxy only matters for what the user approves. Q3.
- Needs a new decision (D-061, the orchestrator logs it): amends D-030 ("auto-allow needs the network off") and D-031 item 4; updates `docs/design.md:378`, `docs/architecture.md` (sections "Permissions and sandbox", the bwrap list) and the README lines on `sandbox_network`.
- `torno sandbox` and the run-task gate stay without network (D-044). TASKS T170 (auto-allow with `sandbox_network = true`) is superseded: the shared network keeps host loopback services and the metadata IP reachable (D-058 "Open"): Q7.
- Linux only. `internal/netproxy` portable parts compile everywhere; fd passing and the bwrap wiring are `_linux.go`. `GOOS=windows go build` must stay green.

## 9. Task split (one task = one branch = one commit)

N1 = torno can do it; N2 = security semantics or a sandbox boundary, review by Claude/Edu. IDs are for the orchestrator to assign.

| id | task | files | risk | needs |
| --- | --- | --- | --- | --- |
| P1 | `netproxy` policy: allowlist parse and match, host normalisation, address classes, host-interface check, `Dialer` with `ControlContext` re-check. No sockets in tests except loopback `httptest` to show denial | `internal/netproxy/policy*.go` | N2 | none |
| P2 | `CONNECT` server over a connection source (`net.Pipe` in tests): parsing, limits, deadlines, 403/405/503, tunnel copy, close on context | `internal/netproxy/connect*.go` | N2 | P1 |
| P3 | fd transport, linux: host receiver (`ReadMsgUnix`, caps, `SO_DOMAIN`/`SO_TYPE` check) and relay (`Listen`, `accept`, `WriteMsgUnix`); tests with an in-process `socketpair` | `internal/netproxy/fdpass_linux.go`, `relay.go`, tests | N2 | P2 |
| P4 | bwrap wiring: socketpair in `ExtraFiles`, bind of the torno binary at `/run/...`, hidden subcommand `relay`, helper runs the command as a child, proxy env, exit code mapping (signal as 128+n). Real-bwrap tests (skip when unusable): reachable allowed host, denied host gets 403, `AF_UNIX` still EPERM, `169.254.169.254` and a loopback service of the host unreachable, helper killed ends the command | `internal/shell/bwrap_linux.go`, `cmd/torno/relay.go`, tests | N2 | P3 |
| P5 | config: `network_allow` (user layer), project AND-narrowing, errors, `config.example.toml`, `docs/cli-contract.md` | `internal/config/*` | N1 | Q1, Q2 answered |
| P6 | permission and wiring: proxy per profile, `wireSandbox` semantics, `SandboxInfo`, architecture/design/README, new decision | `cmd/torno/main.go`, `internal/permission`, docs | N2 | P4, P5 |
| P7 | visibility: slog records, denial list per command, the T132 note | `internal/netproxy`, `internal/tool/builtin` | N1 | P4 |
| P8 | optional: plain `http://` forwarding | `internal/netproxy/forward*.go` | N2 | P2, a real need |
| P9 | optional: SOCKS5 | `internal/netproxy/socks*.go` | N2 | a real need |

Order: P1, P2, P3, P4 in sequence (P1 and P5 can start together); P6 last after P4 and P5; P7 after P4. P4 is the one to review hardest: it moves a file descriptor channel across the sandbox boundary.

## 10. Questions for Edu

1. Config format (section 6): flat `network_allow = [...]`, or a `[network]` table? Entry syntax as proposed?
2. Project-layer semantics: AND with the user list (proposal), or reject any project `network_allow`?
3. `plan` profile without network (proposal), or with the proxy?
4. Deny private ranges (RFC 1918, CGNAT, ULA) by default, unless an IP literal is allowed? Proposal: yes (a LAN router or NAS is as sensitive as loopback). D-060 only lists loopback, link-local, multicast and own addresses.
5. `sandbox_network = true` plus `network_allow`: load error (proposal)?
6. A `net_denied` stream-json event and a counter in the result (contract change), or log and tool-result text only (proposal)?
7. Close T170 as superseded by this work?
8. Use the host's own `HTTPS_PROXY` as the upstream (corporate networks)? Proposal: not in v1.
9. GOMODCACHE is read-only in the sandbox, so `go mod download` cannot write there even with network. Out of scope here; worth its own task?
