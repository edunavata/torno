//go:build linux

package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func scratchRun(t *testing.T, scratch, root, command string) Result {
	t.Helper()
	res, err := Bwrap{Root: root, Scratch: scratch}.Run(context.Background(), Cmd{Command: command, Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// /tmp is the Scratch directory: a command finds what the previous one left,
// what the host put there is visible, the working directory under /tmp is still
// the writable root, and the host /tmp is untouched.
func TestBwrapScratchTmp(t *testing.T) {
	needBwrap(t)
	scratch, root := t.TempDir(), t.TempDir() // both under /tmp when TMPDIR is
	writeFile(t, filepath.Join(scratch, "from-host.txt"), "host\n")

	if got := scratchRun(t, scratch, root, "echo x > /tmp/f && mkdir /tmp/d && echo y > /tmp/d/g && echo z > "+root+"/z"); got.ExitCode != 0 {
		t.Fatalf("first command: %+v", got)
	}
	got := scratchRun(t, scratch, root, "cat /tmp/f /tmp/d/g /tmp/from-host.txt && cd /tmp/d && pwd")
	if got.ExitCode != 0 || got.Output != "x\ny\nhost\n/tmp/d\n" {
		t.Fatalf("second command: %+v", got)
	}
	for path, want := range map[string]string{
		filepath.Join(scratch, "f"):   "x\n",
		filepath.Join(scratch, "d/g"): "y\n",
		filepath.Join(root, "z"):      "z\n",
	} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Errorf("host %s = %q, %v; want %q", path, data, err, want)
		}
	}
	if _, err := os.Stat("/tmp/f"); err == nil {
		t.Error("the sandbox wrote the host /tmp")
	}
}

// A link planted in the scratch directory is only a link on the host: it
// resolves there, outside, and the scratch package refuses it (see its tests);
// here the sandbox cannot be used to write through it.
func TestBwrapScratchLinkToHome(t *testing.T) {
	needBwrap(t)
	scratch, root := t.TempDir(), t.TempDir()
	target := filepath.Join(t.TempDir(), "victim")
	writeFile(t, target, "safe\n")
	res := scratchRun(t, scratch, root, "ln -s "+target+" /tmp/l && echo ok")
	if res.ExitCode != 0 {
		t.Fatalf("ln: %+v", res)
	}
	if got, err := os.Readlink(filepath.Join(scratch, "l")); err != nil || got != target {
		t.Fatalf("link on the host = %q, %v; want %q", got, err, target)
	}
}

func TestBwrapArgsScratch(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	args, err := bwrapArgs("", root, "", []string{outside}, false, "", "", "/host/scratch", false)
	if err != nil {
		t.Fatal(err)
	}
	idx := func(flag string, vals ...string) int {
		for i := 0; i+len(vals) < len(args); i++ {
			if args[i] == flag && slices.Equal(args[i+1:i+1+len(vals)], vals) {
				return i
			}
		}
		return -1
	}
	scratch := idx("--bind", "/host/scratch", "/tmp")
	if scratch < 0 || idx("--tmpfs", "/tmp") >= 0 {
		t.Fatalf("want --bind scratch /tmp and no tmpfs /tmp: %v", args)
	}
	for _, later := range []int{idx("--bind", root, root), idx("--ro-bind", outside, outside)} {
		if later < scratch {
			t.Fatalf("a bind under /tmp comes before the scratch mount: %v", args)
		}
	}
	args, err = bwrapArgs("", root, "", nil, false, "", "", "", false)
	if err != nil || idx("--tmpfs", "/tmp") < 0 {
		t.Fatalf("without scratch /tmp must stay a tmpfs: %v, %v", args, err)
	}
}
