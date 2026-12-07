# impact.py computes per-period (BEFORE/MID/AFTER) tool-failure and wasted-turn metrics, split by session source, from ~/.local/state/torno/sessions/*/*.jsonl.
import collections
import glob
import json
import math
import os
import re

CUT_BEFORE = "2026-12-07T01:00:00"  # first record before this time: BEFORE
CUT_AFTER = "2026-12-07T17:23:49"  # first record from this time on: AFTER (T129 merged)
SNAPSHOT = "2026-12-07T19:40:00"  # sessions born later are ignored: the eval harness keeps running
LIMITS = (50, 60, 80, 100)  # old sessions: a turn count this round looks like a max_turns hit (T91 heuristic)
LIMITS_WIDE = (30, 40) + LIMITS  # plus the other limits seen in end records
GREEN = ("make check", "go test")  # greenCommands in internal/eval/green.go
PERIODS = ("BEFORE", "MID", "AFTER")
SOURCES = ("runtask", "eval", "manual")


def period(t):
    if t < CUT_BEFORE:
        return "BEFORE"
    if t < CUT_AFTER:
        return "MID"
    return "AFTER"


def source(path):
    d = os.path.dirname(path).rsplit("/", 1)[-1]
    if d.startswith("-tmp-torno-eval"):
        return "eval"
    if d.startswith("-home-edu-code-torno-t") and d[len("-home-edu-code-torno-t"):].isdigit():
        return "runtask"
    return "manual"


def norm(s):
    """T91 normalisation: /home paths to <path>, /tmp/torno-eval to <tmp>, other /tmp to <tmpfile>, numbers to N."""
    s = s.split("; use the read tool on it first")[0]  # T111 hint, not part of the failure
    s = re.sub(r"/tmp/torno-eval-\S*", "<tmp>", s)
    s = re.sub(r"/tmp/\S+", "<tmpfile>", s)
    s = re.sub(r"~/\S*", "<path>", s)
    s = re.sub(r"/(?:home|usr|etc|var|run|opt)\S*", "<path>", s)
    s = re.sub(r"\b[\w./-]*\.(?:go|sh|md|jsonl|json|txt|yml|toml)\b", "<path>", s)
    s = re.sub(r"\d+", "N", s)
    return s


# ERRCLASS maps a non-denial tool error to a T91-style class by its text.
ERRCLASS = [
    ("read-before-write", "has not been read in this session"),
    ("old_string not found", "old_string not found"),
    ("repeated read", "repeated read #"),
    ("identical strings", "old_string and new_string are identical"),
    ("multiple matches", "matches in "),
    ("changed on disk", "changed on disk since it was read"),
    ("timeout", "timed out after"),
    ("cancelled", "cancelled; the command"),
    ("test or build output", "--- FAIL"),
    ("test or build output", "=== RUN"),
    ("test or build output", "FAIL\t"),
    ("missing path or argument", "no such file or directory"),
    ("missing path or argument", "not run: missing required argument"),
    ("exit code only", "[exit code"),
]


def errclass(text):
    for name, sub in ERRCLASS:
        if sub in text:
            return name
    return "other"



def shape(cmd):
    """T91 bash shape: first non-cd segment, command plus first argument (path arguments to <arg>)."""
    cmd = re.sub(r"^(?:cd \S+\s*(?:&&|;)\s*)+", "", cmd.strip())
    seg = re.split(r"&&|;|\||\n", cmd)[0].strip()
    toks = seg.split()
    if not toks:
        return ""
    out = [toks[0]]
    if len(toks) > 1:
        a = toks[1]
        if "/" in a or a.startswith("~") or a.startswith("."):
            a = "<arg>"
        out.append(norm(a))
    return " ".join(out)


def denial(m):
    """Classify a tool result as a denial and return (tool, reason), or None."""
    c = m.get("content") or ""
    hit = m.get("denied") or (m.get("is_error") and c.startswith('tool "') and " denied: " in c[:80])
    if not hit:
        return None
    mt = re.match(r'tool "(\w+)" denied: (.*)', c, re.S)
    tool, rest = (mt.group(1), mt.group(2)) if mt else ("?", c)
    rest = rest.split("Nobody can approve this call")[0].rstrip(" .;")  # T111 hint, not part of the reason
    ms = re.match(r'subcommand "([^"]*)": (.*)', rest, re.S)
    rest = 'subcommand "%s": %s' % (shape(ms.group(1)), norm(ms.group(2))) if ms else norm(rest)
    return tool, rest[:110]


def green_after(msgs):
    """Turns after the first green go test/make check, same rule as internal/eval/green.go; -1 if none."""
    pending, green = set(), -1
    for i, m in enumerate(msgs):
        if m["role"] == "assistant":
            for c in m.get("tool_calls") or []:
                if c["name"] == "bash" and any(g in (c.get("input") or {}).get("command", "") for g in GREEN):
                    pending.add(c["id"])
        elif m["role"] == "tool" and m.get("tool_call_id") in pending:
            pending.discard(m["tool_call_id"])
            if not m.get("is_error"):
                green = i
                break
    if green < 0:
        return -1
    return sum(1 for m in msgs[green + 1:] if m["role"] == "assistant")


def pct(n, d):
    return (100.0 * n / d) if d else 0.0


def near_rank(xs, q):
    """Nearest-rank quantile: the ceil(q*n)-th smallest value."""
    if not xs:
        return 0
    xs = sorted(xs)
    return xs[max(0, min(len(xs) - 1, math.ceil(q * len(xs)) - 1))]


new = lambda: dict(sess=0, turns=0, tools=0, den=0, err=0, limit=0, limit_wide=0, toolend=0, turns_list=[],
                   denfam=collections.Counter(), errfam=collections.Counter(),
                   den_sess=collections.defaultdict(set), err_sess=collections.defaultdict(set),
                   green=[], green_sess=0, green_turns_after=0, efter=collections.Counter(),
                   errcls=collections.Counter(), dentool=collections.Counter(), errtool=collections.Counter(),
                   restool=collections.Counter())
S = collections.defaultdict(new)
ROWS = []
files, newest = 0, ""

for f in sorted(glob.glob(os.path.expanduser("~/.local/state/torno/sessions/*/*.jsonl"))):
    lines = []
    for l in open(f):
        if l.strip():
            try:
                r = json.loads(l)
            except ValueError:
                continue
            if r.get("time", "") < SNAPSHOT:  # freeze the data at the snapshot
                lines.append(r)
    if not lines or lines[0]["type"] != "meta":
        continue
    files += 1
    newest = max(newest, lines[0]["time"])
    p, s = period(lines[0]["time"]), source(f)
    d = S[(p, s)]
    sid = os.path.basename(f)[:8]
    d["sess"] += 1
    nden = nerr = 0
    ends = [x for x in lines if x["type"] == "end"]
    msgs = [x["data"] for x in lines if x["type"] == "message"]
    turns = sum(1 for m in msgs if m["role"] == "assistant")
    d["turns"] += turns
    d["turns_list"].append(turns)
    tools = [m for m in msgs if m["role"] == "tool"]
    names = {}
    for m in msgs:
        if m["role"] == "assistant":
            for c in m.get("tool_calls") or []:
                names[c["id"]] = c["name"]
    d["tools"] += len(tools)
    for m in tools:
        dn = denial(m)
        tool = names.get(m.get("tool_call_id"), "?")
        d["restool"][tool] += 1
        if dn:
            d["den"] += 1
            nden += 1
            d["denfam"][dn] += 1
            d["den_sess"][dn].add(sid)
            d["dentool"][dn[0]] += 1
        elif m.get("is_error"):
            d["err"] += 1
            nerr += 1
            text = m.get("content") or ""
            k = tool + " | " + norm(text.strip().split("\n")[0])[:110]
            d["errfam"][k] += 1
            d["err_sess"][k].add(sid)
            d["errcls"][errclass(text)] += 1
            d["errtool"][tool] += 1
    if ends:
        reason = ends[-1]["data"].get("reason")
        d["efter"][reason] += 1
        if reason == "max_turns":
            d["limit"] += 1
            d["limit_wide"] += 1
    elif msgs and msgs[-1]["role"] == "tool":
        d["toolend"] += 1
        if turns in LIMITS:
            d["limit"] += 1
        if turns in LIMITS_WIDE:
            d["limit_wide"] += 1
    if s == "eval":
        ga = green_after(msgs)
        if ga >= 0:
            d["green_sess"] += 1
            d["green"].append(ga)
            d["green_turns_after"] += ga
    ROWS.append((p, s, sid, turns, nden, nerr))

print("== snapshot ==")
print("session files with a meta line", files, "newest first record", newest)


def table1():
    print("== 1. size ==")
    for p in PERIODS:
        for s in SOURCES:
            d = S[(p, s)]
            print("|", p, "|", s, "|", d["sess"], "|", d["turns"], "|", d["tools"], "|",
                  "%.2f" % (d["turns"] / d["sess"] if d["sess"] else 0), "|")


def table2():
    print("== 2. denials and errors ==")
    for p in PERIODS:
        for s in SOURCES:
            d = S[(p, s)]
            print("|", p, "|", s, "|", d["den"], "|", "%.2f" % pct(d["den"], d["tools"]), "|",
                  "%.2f" % pct(d["den"], d["turns"]), "|", d["err"], "|",
                  "%.2f" % pct(d["err"], d["tools"]), "|", "%.2f" % pct(d["err"], d["turns"]), "|")


def table3():
    print("== 3. endings and turns ==")
    for p in PERIODS:
        for s in SOURCES:
            d = S[(p, s)]
            print("|", p, "|", s, "|", d["limit"], "|", "%.1f" % pct(d["limit"], d["sess"]), "|",
                  d["limit_wide"], "|", "%.1f" % pct(d["limit_wide"], d["sess"]), "|", d["toolend"],
                  "|", "%.1f" % pct(d["toolend"], d["sess"]), "|",
                  near_rank(d["turns_list"], 0.5), "|", near_rank(d["turns_list"], 0.9), "|",
                  dict(d["efter"]), "|")


def topfam(periods, field, sess_field, n):
    top = collections.Counter()
    allsess = collections.defaultdict(set)
    for p in periods:
        for s in SOURCES:
            top.update(S[(p, s)][field])
            for k, v in S[(p, s)][sess_field].items():
                allsess[k] |= v
    out = []
    for k, v in top.most_common(n):
        ev = sum(S[(p, "eval")][field][k] for p in periods)
        out.append((v, len(allsess[k]), ev, k))
    return out


def table4():
    print("== 4. AFTER top 10 denials (count, sessions, of which eval, reason) ==")
    for r in topfam(("AFTER",), "denfam", "den_sess", 10):
        print("|", r[0], "|", r[1], "|", r[2], "|", r[3], "|")
    print("== 4b. AFTER top 10 errors ==")
    for r in topfam(("AFTER",), "errfam", "err_sess", 10):
        print("|", r[0], "|", r[1], "|", r[2], "|", r[3], "|")
    print("== 4c. BEFORE top 10 denials / errors ==")
    for r in topfam(("BEFORE",), "denfam", "den_sess", 10):
        print("|", r[0], "|", r[1], "|", r[3], "|")
    for r in topfam(("BEFORE",), "errfam", "err_sess", 10):
        print("|", r[0], "|", r[1], "|", r[3], "|")
    print("== 4d. MID top 10 denials / errors ==")
    for r in topfam(("MID",), "denfam", "den_sess", 10):
        print("|", r[0], "|", r[1], "|", r[3], "|")
    for r in topfam(("MID",), "errfam", "err_sess", 10):
        print("|", r[0], "|", r[1], "|", r[3], "|")


def table5():
    print("== 5. eval turns after the first green check ==")
    for p in PERIODS:
        d = S[(p, "eval")]
        g = d["green"]
        print("|", p, "|", d["sess"], "|", d["green_sess"], "|", "%.1f" % pct(d["green_sess"], d["sess"]), "|",
              near_rank(g, 0.5) if g else "-", "|", near_rank(g, 0.9) if g else "-", "|",
              d["green_turns_after"], "|", d["turns"], "|", "%.1f" % pct(d["green_turns_after"], d["turns"]), "|")


def table6():
    print("== 6. AFTER sessions with incidents (top 5 by errors, top 5 by denials) ==")
    after = [r for r in ROWS if r[0] == "AFTER"]
    for r in sorted(after, key=lambda r: -r[5])[:5]:
        print("|", r[1], "|", r[2], "|", r[3], "|", r[4], "|", r[5], "|")
    print("--")
    for r in sorted(after, key=lambda r: -r[4])[:5]:
        print("|", r[1], "|", r[2], "|", r[3], "|", r[4], "|", r[5], "|")


def table7():
    print("== 7. non-denial errors by class (count, per 100 tool calls) ==")
    for p in PERIODS:
        for s in SOURCES:
            d = S[(p, s)]
            if not d["errcls"]:
                continue
            print("|", p, "|", s, "|", "; ".join("%s %d (%.2f)" % (k, v, pct(v, d["tools"]))
                                                 for k, v in d["errcls"].most_common()))
    print("== 7b. incidents by tool (tool: results, denials, errors, errors per 100) ==")
    for p in PERIODS:
        for s in SOURCES:
            d = S[(p, s)]
            parts = []
            for t, n in d["restool"].most_common():
                parts.append("%s %d/%d/%d %.2f" % (t, n, d["dentool"][t], d["errtool"][t], pct(d["errtool"][t], n)))
            print("|", p, "|", s, "|", "; ".join(parts), "|")


table1()
table2()
table3()
table4()
table5()
table6()
table7()
