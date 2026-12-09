package agent

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

func TestSystemPrompt(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	got := SystemPrompt(reg, "RULE-X")
	for _, want := range []string{runtime.GOOS, "read", "RULE-X"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	// The working directory is not part of the cacheable prompt, only of the
	// note that opens the first user message.
	if strings.Contains(got, "/work/dir") {
		t.Errorf("system prompt names the working directory:\n%s", got)
	}
	// Neither is the permission profile: it changes from run to run, so it goes
	// in the note with the working directory, never in the cached prompt.
	if strings.Contains(got, "Permission profile") {
		t.Errorf("system prompt names the permission profile:\n%s", got)
	}
	if note, want := WorkspaceNote("/work/dir", "ask", false, false, nil), "Working directory: /work/dir\n"+askLine; note != want {
		t.Errorf("WorkspaceNote(/work/dir, ask) = %q, want %q", note, want)
	}
	if note := WorkspaceNote("", "ask", false, false, nil); note != "" {
		t.Errorf("WorkspaceNote(\"\") = %q, want no note", note)
	}
}

// The lines of the note, as the code fixes them: the table below pins the
// wording the model is sent. Profile edit has two permission lines: the second
// is the one the model gets when the run does not auto-allow bash in its
// sandbox. The scratch line is per profile and sandbox, because only some of
// them let a write to /tmp really happen (scratchLine).
const (
	planLine = "Permission profile: plan (read-only). Do not write or edit files or run commands that change state; give the result in your reply."
	askLine  = "Permission profile: ask. In -p only read-only calls run: the read, glob and grep tools and read-only commands " +
		"(ls, cat, grep, git log/status/diff and similar). Edits, writes, builds and tests (go test, go vet, make) and network " +
		"need your user's approval, which a -p run cannot give, so they are denied: put the intended change in your reply instead."
	editLine = "Permission profile: edit. File edits in the working directory are allowed (protected paths such as .git/ ask); " +
		"bash runs in the sandbox without asking and may write inside the working directory and /tmp."
	editAskLine = "Permission profile: edit. File edits in the working directory are allowed (protected paths such as .git/ ask); " +
		"bash commands other than read-only ones need approval, which a -p run cannot give, so they are denied."

	scratchShared = "/tmp is a private scratch directory for this session, shared by the file tools and bash, deleted when the session ends."
	scratchAsk    = "/tmp is a private scratch directory for the file tools (write needs approval in ask); bash cannot write there."
	scratchPlan   = "/tmp is a private scratch directory for this session; in plan bash may write there, the file tools may not, and nothing else is writable."
	scratchEdit   = "/tmp is a private scratch directory for the file tools; bash cannot write there."

	processLine = "bash runs in its own process namespace: processes outside the sandbox (the user's other programs, their logs and output) are not visible; ask the user for paths or output instead of searching for them."

	networkHead  = "\nNetwork: limited to allowlisted HTTPS hosts through a proxy (HTTPS_PROXY is set); other destinations are refused with 403. Allowed: "
	readDirsLine = "Read-only directories (read, glob, grep and read-only bash only; no edits): "
)

// TestWorkspaceNote pins the note per permission profile, with and without the
// scratch directory, the read-only --add-dir directories, the sandbox that
// auto-allows bash (which also gives bash its own process namespace) and the
// egress proxy. The profile line sits right after the working directory one, and
// every line keeps its place.
func TestWorkspaceNote(t *testing.T) {
	allow := []string{"github.com", "proxy.golang.org"}
	tests := []struct {
		name     string
		cwd      string
		profile  string
		scratch  bool
		autoBash bool
		network  []string
		dirs     []string
		want     string
	}{
		{"plan", "/work/dir", "plan", false, false, nil, nil, "Working directory: /work/dir\n" + planLine},
		{"ask", "/work/dir", "ask", false, false, nil, nil, "Working directory: /work/dir\n" + askLine},
		{"edit", "/work/dir", "edit", false, true, nil, nil, "Working directory: /work/dir\n" + editLine + "\n" + processLine},
		{"edit without auto-allowed bash", "/work/dir", "edit", false, false, nil, nil,
			"Working directory: /work/dir\n" + editAskLine},
		{"plan with auto-allowed bash", "/work/dir", "plan", false, true, nil, nil,
			"Working directory: /work/dir\n" + planLine + "\n" + processLine},
		{"ask with auto-allowed bash", "/work/dir", "ask", false, true, nil, nil,
			"Working directory: /work/dir\n" + askLine + "\n" + processLine},
		{"plan with dirs", "/work/dir", "plan", false, false, nil, []string{"/refs/a", "/refs/b"},
			"Working directory: /work/dir\n" + planLine + "\n" + readDirsLine + "/refs/a, /refs/b"},
		{"ask with dirs", "/work/dir", "ask", false, false, nil, []string{"/refs/a", "/refs/b"},
			"Working directory: /work/dir\n" + askLine + "\n" + readDirsLine + "/refs/a, /refs/b"},
		{"edit with dirs", "/work/dir", "edit", false, true, nil, []string{"/refs/a", "/refs/b"},
			"Working directory: /work/dir\n" + editLine + "\n" + processLine + "\n" + readDirsLine + "/refs/a, /refs/b"},
		{"edit with dirs without auto-allowed bash", "/work/dir", "edit", false, false, nil, []string{"/refs/a", "/refs/b"},
			"Working directory: /work/dir\n" + editAskLine + "\n" + readDirsLine + "/refs/a, /refs/b"},
		{"plan with scratch", "/work/dir", "plan", true, false, nil, nil,
			"Working directory: /work/dir\n" + planLine + "\n" + scratchPlan},
		{"ask with scratch", "/work/dir", "ask", true, false, nil, nil,
			"Working directory: /work/dir\n" + askLine + "\n" + scratchAsk},
		{"edit with scratch", "/work/dir", "edit", true, true, nil, nil,
			"Working directory: /work/dir\n" + editLine + "\n" + scratchShared + "\n" + processLine},
		{"edit with scratch without auto-allowed bash", "/work/dir", "edit", true, false, nil, nil,
			"Working directory: /work/dir\n" + editAskLine + "\n" + scratchEdit},
		{"ask with scratch and dirs", "/work/dir", "ask", true, false, nil, []string{"/refs/a"},
			"Working directory: /work/dir\n" + askLine + "\n" + scratchAsk + "\n" + readDirsLine + "/refs/a"},
		{"edit with scratch, proxy and dirs", "/work/dir", "edit", true, true, allow, []string{"/refs/a"},
			"Working directory: /work/dir\n" + editLine + "\n" + scratchShared + "\n" + processLine + networkHead + "github.com, proxy.golang.org" +
				"\n" + readDirsLine + "/refs/a"},
		{"edit with proxy but no auto-allowed bash", "/work/dir", "edit", false, false, allow, nil,
			"Working directory: /work/dir\n" + editAskLine},
		{"no profile", "/work/dir", "", false, false, nil, nil, "Working directory: /work/dir"},
		{"unknown profile", "/work/dir", "acceptEdits", false, true, nil, nil, "Working directory: /work/dir\n" + processLine},
		{"empty cwd", "", "plan", false, false, nil, []string{"/refs/a"}, ""},
		{"empty cwd with scratch", "", "ask", true, false, nil, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WorkspaceNote(tt.cwd, tt.profile, tt.scratch, tt.autoBash, tt.network, tt.dirs...); got != tt.want {
				t.Errorf("WorkspaceNote(%q, %q, %v, %v) = %q, want %q", tt.cwd, tt.profile, tt.scratch, tt.autoBash, got, tt.want)
			}
		})
	}
}

// TestWorkspaceNotePerProfileAndProxy crosses the profile and sandbox cases the
// note tells apart with the egress proxy on and off, and checks every line the
// note can carry: the profile line of that profile alone, the scratch line that
// is true for it, the process namespace line of the sandbox wherever bash runs
// in it, and the allowlist only for profile edit with the sandbox that
// auto-allows bash and the proxy active (nowhere else can bash reach it).
func TestWorkspaceNotePerProfileAndProxy(t *testing.T) {
	entries := []string{"github.com", "proxy.golang.org"}
	cases := []struct {
		name        string
		profile     string
		autoBash    bool
		profileLine string
		scratchLine string
	}{
		{"plan", "plan", false, planLine, scratchPlan},
		{"ask", "ask", false, askLine, scratchAsk},
		{"plan with auto-allowed bash", "plan", true, planLine, scratchPlan},
		{"ask with auto-allowed bash", "ask", true, askLine, scratchAsk},
		{"edit with auto-allowed bash", "edit", true, editLine, scratchShared},
		{"edit without auto-allowed bash", "edit", false, editAskLine, scratchEdit},
	}
	profileLines := []string{planLine, askLine, editLine, editAskLine}
	scratchLines := []string{scratchShared, scratchAsk, scratchPlan, scratchEdit}

	for _, c := range cases {
		for _, proxy := range []bool{false, true} {
			name := c.name
			if proxy {
				name += " with proxy"
			} else {
				name += " without proxy"
			}
			t.Run(name, func(t *testing.T) {
				var network []string
				if proxy {
					network = entries
				}
				// Without the scratch directory only the profile and network
				// lines are there; with it the scratch line as well.
				plain := WorkspaceNote("/work/dir", c.profile, false, c.autoBash, network)
				note := WorkspaceNote("/work/dir", c.profile, true, c.autoBash, network)

				for _, l := range profileLines {
					if want, got := l == c.profileLine, strings.Contains(plain, l); got != want {
						t.Errorf("profile line %q present = %v, want %v", l, got, want)
					}
				}
				for _, l := range scratchLines {
					if want, got := l == c.scratchLine, strings.Contains(note, l); got != want {
						t.Errorf("scratch line %q present = %v, want %v", l, got, want)
					}
				}
				wantNet := proxy && c.profile == "edit" && c.autoBash
				if got := strings.Contains(note, networkHead); got != wantNet {
					t.Errorf("network line present = %v, want %v", got, wantNet)
				}
				for _, e := range entries {
					if got := strings.Contains(note, e); got != wantNet {
						t.Errorf("allowlist entry %q present = %v, want %v", e, got, wantNet)
					}
				}
				// The process namespace is the sandbox's, so its line follows
				// autoBash alone, whatever the profile is.
				if strings.Contains(plain, processLine) != c.autoBash || strings.Contains(note, processLine) != c.autoBash {
					t.Errorf("process line present in %q / %q, want %v", plain, note, c.autoBash)
				}
			})
		}
	}
}

// TestPromptPrefixStableAcrossTurnsAndSessions runs one session with two turns
// and a second fresh session in the same working directory, and checks that the
// provider sees the very same cacheable prefix every time: the system prompt and
// the tool definitions, byte for byte. Anything per-session (the working
// directory, the session id, the date) belongs to the first user message.
func TestPromptPrefixStableAcrossTurnsAndSessions(t *testing.T) {
	dir := t.TempDir()
	echo := &fakeTool{name: "echo", schema: `{"type":"object"}`}
	echo.run = func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{Content: "ok"}, nil
	}

	reg := tool.NewRegistry()
	if err := reg.Register(echo); err != nil {
		t.Fatal(err)
	}
	system := SystemPrompt(reg, "RULE-A")
	note := WorkspaceNote(dir, "plan", false, true, nil)

	// Session A: a tool call, then the answer. One Run, two model calls.
	a := &fakeProvider{scripts: [][]step{
		{call("c1", "echo", `{}`), fin(llm.FinishToolCalls)},
		{text("done"), fin(llm.FinishStop)},
	}}
	agentA := newAgent(t, a, Config{System: system, WorkspaceNote: note, SessionID: "sess-A"}, echo)
	if r := endOf(t, drain(t, agentA, context.Background(), "go")).Reason; r != llm.FinishStop {
		t.Fatalf("session A ended on %q, want %q", r, llm.FinishStop)
	}

	// Session B: a fresh session in the same directory, with its own id.
	b := &fakeProvider{scripts: [][]step{{text("hi"), fin(llm.FinishStop)}}}
	agentB := newAgent(t, b, Config{System: system, WorkspaceNote: note, SessionID: "sess-B"}, echo)
	if r := endOf(t, drain(t, agentB, context.Background(), "go")).Reason; r != llm.FinishStop {
		t.Fatalf("session B ended on %q, want %q", r, llm.FinishStop)
	}

	reqs := append(append([]llm.Request(nil), a.reqs...), b.reqs...)
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	wantTools := toolsJSON(t, reqs[0])
	for i, r := range reqs {
		if r.System != reqs[0].System {
			t.Errorf("request %d system differs from the first:\n%q\n%q", i, r.System, reqs[0].System)
		}
		if got := toolsJSON(t, r); got != wantTools {
			t.Errorf("request %d tools differ:\n%s\n%s", i, got, wantTools)
		}
		for _, leaked := range []string{"sess-A", "sess-B", dir, time.Now().Format("2006-01-02")} {
			if strings.Contains(r.System, leaked) {
				t.Errorf("request %d system carries the per-session value %q:\n%s", i, leaked, r.System)
			}
		}
	}

	// The working directory moved to the first user message of each session, and
	// stays there: the history is only appended to.
	for i, p := range []*fakeProvider{a, b} {
		first := p.reqs[0].Messages[0]
		if first.Role != llm.RoleUser || !strings.Contains(first.Content, dir) {
			t.Errorf("session %d first message = %+v, want a user message naming %s", i, first, dir)
		}
	}
	if a.reqs[1].Messages[0].Content != a.reqs[0].Messages[0].Content {
		t.Errorf("session A re-sent a different first message:\n%q\n%q",
			a.reqs[0].Messages[0].Content, a.reqs[1].Messages[0].Content)
	}
}

// TestWorkspaceNoteInFirstUserMessage checks that the note named by
// Config.WorkspaceNote opens the first user message of the session, in every
// request, and only there: it never reaches the system prompt, and a second
// turn does not send it again.
func TestWorkspaceNoteInFirstUserMessage(t *testing.T) {
	dir := t.TempDir()
	note := WorkspaceNote(dir, "plan", false, true, nil)
	echo := okTool("echo")

	reg := tool.NewRegistry()
	if err := reg.Register(echo); err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "echo", `{}`), fin(llm.FinishToolCalls)},
		{text("done"), fin(llm.FinishStop)},
		{text("again"), fin(llm.FinishStop)},
	}}
	a := newAgent(t, p, Config{System: SystemPrompt(reg, ""), WorkspaceNote: note}, echo)

	// First turn: a tool call, then the answer. Second turn: a plain answer.
	for _, in := range []string{"go", "more"} {
		if r := endOf(t, drain(t, a, context.Background(), in)).Reason; r != llm.FinishStop {
			t.Fatalf("turn %q ended on %q, want %q", in, r, llm.FinishStop)
		}
	}

	if len(p.reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(p.reqs))
	}
	for i, req := range p.reqs {
		if strings.Contains(req.System, dir) {
			t.Errorf("request %d system carries the workspace note:\n%s", i, req.System)
		}
		first := req.Messages[0]
		if first.Role != llm.RoleUser || !strings.HasPrefix(first.Content, note+"\n\n") {
			t.Errorf("request %d first message = %+v, want the note %q first", i, first, note)
		}
		if n := strings.Count(first.Content, note); n != 1 {
			t.Errorf("request %d carries the note %d times:\n%q", i, n, first.Content)
		}
	}
	if got := p.reqs[0].Messages[0].Content; got != note+"\n\ngo" {
		t.Errorf("first message = %q, want the note then the input", got)
	}
	// The note is written in the first message alone: the second turn appends
	// its own user message and leaves that first one as it was.
	if got := p.reqs[2].Messages[0].Content; got != p.reqs[0].Messages[0].Content {
		t.Errorf("second turn first message = %q, want %q", got, p.reqs[0].Messages[0].Content)
	}
	if got := p.reqs[2].Messages[len(p.reqs[2].Messages)-1].Content; got != "more" {
		t.Errorf("second turn last message = %q, want the input alone", got)
	}
}

// TestSystemPromptSaysEditTools checks that the fixed system prompt tells the
// model to change files with the edit and write tools, not with bash, and that
// the wording holds in every profile: it advises even where bash may write
// (profile edit with the sandbox on) and warns against retrying a denied call
// (plan, ask, sandbox off), so it never claims bash cannot write.
func TestSystemPromptSaysEditTools(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	got := SystemPrompt(reg, "")
	want := "- Change files with the edit and write tools, not with bash redirects, sed -i or scripts, even where bash is allowed to write. If a bash call is denied or hits the sandbox, do not retry the same change through another command."
	if !strings.Contains(got, want) {
		t.Errorf("system prompt lacks %q:\n%s", want, got)
	}
	if strings.Contains(got, "bash cannot write files") {
		t.Errorf("system prompt still claims bash cannot write files:\n%s", got)
	}
	// The instruction is fixed text: a project instruction does not change it.
	if withInstr := SystemPrompt(reg, "RULE-X"); !strings.Contains(withInstr, want) {
		t.Errorf("system prompt with instructions lacks %q:\n%s", want, withInstr)
	}
}

// TestSystemPromptDeniedToolRule checks the rule that follows a failure: the
// model must not retry a denied or sandbox-limited call through another
// command, which is how it used to route around a block (C3).
func TestSystemPromptDeniedToolRule(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	got := SystemPrompt(reg, "")
	want := "- If a tool fails, read the error and try a different approach. If the call was denied or hit the sandbox, do not retry the same intent through another command: adapt the plan or say in your answer what you could not do."
	if !strings.Contains(got, want) {
		t.Errorf("system prompt lacks %q:\n%s", want, got)
	}
}

// TestSystemPromptOutlineThreshold checks the one threshold for calling outline
// first: the run-task preamble tells the model the same number (C1).
func TestSystemPromptOutlineThreshold(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	got := SystemPrompt(reg, "")
	for _, want := range []string{"For files over 200 lines", "call outline first"} {
		if !strings.Contains(got, want) {
			t.Errorf("system prompt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "150 lines") {
		t.Errorf("system prompt still carries the old threshold:\n%s", got)
	}
}

// TestSystemPromptSaysReadBeforeEdit checks that the fixed prompt tells the
// model to read a file with the read tool before editing it, and that reading
// it through bash does not count: otherwise the edit tool refuses the call (the
// session has no read to compare the file against) and the turn is wasted.
func TestSystemPromptSaysReadBeforeEdit(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	want := "- Read a file with the read tool before editing it; reading it through bash does not count."
	got := SystemPrompt(reg, "")
	if !strings.Contains(got, want) {
		t.Errorf("system prompt lacks %q:\n%s", want, got)
	}
	// The instruction is fixed text: a project instruction does not change it.
	if withInstr := SystemPrompt(reg, "RULE-X"); !strings.Contains(withInstr, want) {
		t.Errorf("system prompt with instructions lacks %q:\n%s", want, withInstr)
	}
}

// toolsJSON is the tool definitions of a request as the provider serializes them.
func toolsJSON(t *testing.T, r llm.Request) string {
	t.Helper()
	b, err := json.Marshal(r.Tools)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestNetworkNote(t *testing.T) {
	head := networkHead
	many := []string{"a.com", "b.com", "c.com", "d.com", "e.com", "f.com", "g.com", "h.com", "i.com", "j.com", "k.com", "l.com"}
	tests := []struct {
		name    string
		entries []string
		want    string
	}{
		{"two", []string{"github.com", "*.example.com"}, head + "github.com, *.example.com"},
		{"ten", many[:10], head + strings.Join(many[:10], ", ")},
		{"more than ten", many, head + strings.Join(many[:10], ", ") + " (and 2 more)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := networkNote(tt.entries); got != tt.want {
				t.Errorf("networkNote = %q, want %q", got, tt.want)
			}
		})
	}
}
