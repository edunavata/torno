# aftergreen.py measures, for the AFTER eval sessions, the turns and the cost spent after the
# first green "make check" / "go test", per scenario and per model. It reuses impact.py for the
# period, source, snapshot and statistics helpers, and load.py for the session loading.
# Run from the repository root: python3 -I docs/ideas/logstats/aftergreen.py
#
# Two green rules:
#   - loose: the rule of internal/eval/green.go (and of polish-impact.md): the first
#     "make check"/"go test" call whose tool result is not an error.
#   - strict: the rule of this doc. Not an error AND the output shows neither a vacuous pass
#     ("no test files": the repo ships no visible tests, so the stub passes) nor a failure
#     whose exit status was masked by the command (a pipe, "; true"): "--- FAIL", "FAIL\t",
#     a build error line ("# " plus a package path), "cannot find package",
#     "[setup failed]", "[build failed]".
# Every table below uses the strict rule; one comparison table shows both.
import collections
import contextlib
import io
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
sys.dont_write_bytecode = True  # a rerun must not leave __pycache__ in the checkout

with contextlib.redirect_stdout(io.StringIO()):
    import impact  # period, source, SNAPSHOT, GREEN, near_rank, pct (prints its own tables)

import load  # rows: [(path, [record, ...])]

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
TASKS = os.path.join(ROOT, "eval", "tasks")
EDIT_TOOLS = ("edit", "write")  # tools that change the working tree
# BRIEF is the input fields a tool call may show in an excerpt: never file contents. The
# second key covers the models that send "file" instead of "path".
BRIEF = {"bash": ("command",), "read": ("path", "file"), "edit": ("path", "file"),
         "write": ("path", "file"), "glob": ("pattern", "path"), "grep": ("pattern", "path"),
         "outline": ("path", "file")}
NO_TEST_FILES = "no test files"
MASKED_FAILS = ("--- FAIL", "FAIL\t")
BUILD_LINE = re.compile(r"(?m)^# [\w./-]+")  # "# <package path>" of a failed build
BUILD_ERRORS = ("cannot find package", "[setup failed]", "[build failed]")
VACUOUS_KINDS = ("no test files", "masked FAIL", "build error")  # report order


def prompts():
    """scenario name -> normalised prompt.md text."""
    out = {}
    for name in sorted(os.listdir(TASKS)):
        p = os.path.join(TASKS, name, "prompt.md")
        if os.path.isfile(p):
            out[name] = open(p).read().strip()
    return out


def scenario_of(user, prompts):
    """The scenario whose prompt.md is the user message, exact or prefix; "" if none or many."""
    hits = [k for k, v in prompts.items() if user == v]
    if not hits:
        hits = [k for k, v in prompts.items()
                if (len(v) >= 200 and user.startswith(v)) or (len(user) >= 200 and v.startswith(user))]
    return hits[0] if len(hits) == 1 else ""


def vacuous_kind(out):
    """Kind of vacuous green of a check output, "" for a real pass.

    The kinds partition the vacuous greens; a run with no tests at all wins over a build error,
    which wins over a test failure (a build error is reported with "FAIL\t<pkg> [build failed]").
    """
    if NO_TEST_FILES in out:
        return "no test files"
    if BUILD_LINE.search(out) or any(s in out for s in BUILD_ERRORS):
        return "build error"
    if any(s in out for s in MASKED_FAILS):
        return "masked FAIL"
    return ""


def green_index(msgs, strict=False):
    """(index of the tool message that answers the first green bash call, its command), or (-1, "").

    loose: same rule as green.go, the first "make check"/"go test" call whose result is not an
    error. strict: also skip a result that is not a real pass (vacuous_kind).
    """
    pending = {}
    for i, m in enumerate(msgs):
        if m["role"] == "assistant":
            for c in m.get("tool_calls") or []:
                cmd = (c.get("input") or {}).get("command", "")
                if c["name"] == "bash" and any(g in cmd for g in impact.GREEN):
                    pending[c["id"]] = cmd
        elif m["role"] == "tool" and m.get("tool_call_id") in pending:
            cmd = pending.pop(m["tool_call_id"])
            if m.get("is_error"):
                continue
            if strict and vacuous_kind(m.get("content") or ""):
                continue
            return i, cmd
    return -1, ""


def check_results(msgs):
    """is_error of every finished "make check"/"go test" call, in call order."""
    pending, out = set(), []
    for m in msgs:
        if m["role"] == "assistant":
            for c in m.get("tool_calls") or []:
                if c["name"] == "bash" and any(g in (c.get("input") or {}).get("command", "")
                                               for g in impact.GREEN):
                    pending.add(c["id"])
        elif m["role"] == "tool" and m.get("tool_call_id") in pending:
            pending.discard(m["tool_call_id"])
            out.append(bool(m.get("is_error")))
    return out


def after_metrics(msgs, idx, usage):
    """The model calls after msgs[idx], for one green rule: turns, tool calls, cost, check state.

    idx is the green tool message, or -1 when the session never reached green under that rule.
    """
    first_turn = turns_after = 0
    after = []
    if idx >= 0:
        first_turn = sum(1 for m in msgs[:idx + 1] if m["role"] == "assistant")
        t = first_turn
        for m in msgs[idx + 1:]:
            if m["role"] != "assistant":
                continue
            t += 1
            turns_after += 1
            for c in m.get("tool_calls") or []:
                after.append((t, c["name"], c.get("input")))
    checks = check_results(msgs)
    after_checks = check_results(msgs[idx + 1:]) if idx >= 0 else []
    return dict(
        green=idx >= 0,
        turns_after=turns_after, first_turn=first_turn, after=after,
        cost_after=sum(u["cost_usd"] for u in usage if u["turn"] > first_turn) if idx >= 0 else 0.0,
        red=bool(checks and checks[-1]),           # the last check of the session is red
        red_after=bool(after_checks and after_checks[-1]),
        recheck=any(n == "bash" and any(g in (i or {}).get("command", "") for g in impact.GREEN)
                    for _, n, i in after),
        edits=any(n in EDIT_TOOLS for _, n, i in after),
        bash_write=any(n == "bash" and re.search(r"sed -i|<<|tee ", (i or {}).get("command", ""))
                       for _, n, i in after),
    )


def brief(name, inp):
    """One line: the tool name and the one input field that is not file contents."""
    v = ""
    for key in BRIEF.get(name, ()):
        if (inp or {}).get(key):
            v = str(inp[key]).split("\n")[0]
            break
    return " ".join(v.split())[:100]


def load_sessions():
    """The AFTER eval sessions of the snapshot, plus (unmatched, mismatches, vacuous greens)."""
    known = prompts()
    sessions, unmatched, mismatch = [], 0, 0
    vacuous = collections.Counter()
    for path, lines in load.rows:
        if impact.source(path) != "eval":
            continue
        L = [r for r in lines if r.get("time", "") < impact.SNAPSHOT]
        if not L or L[0].get("type") != "meta" or impact.period(L[0]["time"]) != "AFTER":
            continue
        msgs = [x["data"] for x in L if x["type"] == "message"]
        user = next((m["content"].strip() for m in msgs if m["role"] == "user"), "")
        sc = scenario_of(user, known)
        if not sc:
            unmatched += 1
        usage = [x["data"] for x in L if x["type"] == "usage"]
        lo, _ = green_index(msgs)                        # green.go's rule
        gi, green_cmd = green_index(msgs, strict=True)   # the rule of this doc
        if (lo >= 0) != (impact.green_after(msgs) >= 0):  # same rule as impact.py/green.go
            mismatch += 1
        kind = vacuous_kind((msgs[lo].get("content") or "")) if lo >= 0 else ""
        if kind:  # the first loose green of the session was not a real pass
            vacuous[kind] += 1
        sessions.append(dict(
            id=os.path.basename(path)[:8], scenario=sc or "unmatched",
            model=L[0]["data"].get("model") or "?",
            turns=sum(1 for m in msgs if m["role"] == "assistant"),
            green_cmd=green_cmd, vacuous=kind,
            cost_total=sum(u["cost_usd"] for u in usage),
            loose=after_metrics(msgs, lo, usage),
            strict=after_metrics(msgs, gi, usage),
        ))
    return sessions, unmatched, mismatch, vacuous


def median_p90(xs):
    return (impact.near_rank(xs, 0.5), impact.near_rank(xs, 0.9)) if xs else ("-", "-")


def group_table(title, key, sessions, rule):
    """One markdown row per group, sorted by turns after green, under one green rule."""
    groups = collections.defaultdict(list)
    for s in sessions:
        groups[s[key]].append(s)
    rows = []
    for name, g in groups.items():
        gg = [s for s in g if s[rule]["green"]]
        after = [s[rule]["turns_after"] for s in gg]
        cost_after = sum(s[rule]["cost_after"] for s in gg)
        cost_total = sum(s["cost_total"] for s in g)
        med, p90 = median_p90(after)
        rows.append((sum(after), name, len(g), len(gg), med, p90, cost_after, cost_total))
    rows.sort(key=lambda r: (-r[0], r[1]))
    print("### %s" % title)
    print("| %s | sessions | reached green | turns after green (sum) | median | p90 |"
          " cost after green ($) | total cost ($) | cost after green (%% of total) |" % key)
    print("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for r in rows:
        print("| %s | %d | %d | %d | %s | %s | %.4f | %.4f | %.1f |"
              % (r[1], r[2], r[3], r[0], r[4], r[5], r[6], r[7], impact.pct(r[6], r[7])))


def totals_row(label, rule, sessions, turns, cost_total):
    """One row of the loose/strict comparison: the totals over every session."""
    gg = [s for s in sessions if s[rule]["green"]]
    after = [s[rule]["turns_after"] for s in gg]
    ca = sum(s[rule]["cost_after"] for s in gg)
    med, p90 = median_p90(after)
    return "| %s | %d (%.1f%%) | %d | %.1f | %s | %s | %.4f | %.1f |" % (
        label, len(gg), impact.pct(len(gg), len(sessions)), sum(after),
        impact.pct(sum(after), turns), med, p90, ca, impact.pct(ca, cost_total))


def main():
    sessions, unmatched, mismatch, vacuous = load_sessions()
    turns = sum(s["turns"] for s in sessions)
    ct = sum(s["cost_total"] for s in sessions)
    green = [s for s in sessions if s["strict"]["green"]]
    after = [s["strict"]["turns_after"] for s in green]
    ca = sum(s["strict"]["cost_after"] for s in green)
    med, p90 = median_p90(after)
    print("## 1. Sessions")
    print()
    print("- snapshot %s, AFTER eval sessions: %d" % (impact.SNAPSHOT, len(sessions)))
    print("- matched to a scenario: %d, unmatched: %d" % (len(sessions) - unmatched, unmatched))
    print("- reached green (strict): %d (%.1f%%)"
          % (len(green), impact.pct(len(green), len(sessions))))
    print("- turns after green (strict): %d of %d (%.1f%%), median %s, p90 %s"
          % (sum(after), turns, impact.pct(sum(after), turns), med, p90))
    print("- cost after green (strict): $%.4f of $%.4f (%.1f%%)" % (ca, ct, impact.pct(ca, ct)))
    print("- green/usage rule mismatches (loose vs impact.green_after): %d" % mismatch)
    print("- first greens that are vacuous: %d of %d loose greens"
          % (sum(vacuous.values()), sum(1 for s in sessions if s["loose"]["green"])))
    print()
    print("### Loose versus strict, totals")
    print()
    print("| rule | reached green | turns after green (sum) | turns after green (% of turns) |"
          " median | p90 | cost after green ($) | cost after green (% of total) |")
    print("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    print(totals_row("loose (internal/eval/green.go)", "loose", sessions, turns, ct))
    print(totals_row("strict (this doc)", "strict", sessions, turns, ct))
    print()
    print("### Vacuous first greens (loose rule)")
    print()
    print("| kind | sessions |")
    print("| --- | ---: |")
    for kind in VACUOUS_KINDS:
        print("| %s | %d |" % (kind, vacuous.get(kind, 0)))
    print("| total | %d |" % sum(vacuous.values()))
    print()
    print("## 2. Per scenario")
    print()
    group_table("Turns and cost after green per scenario", "scenario", sessions, "strict")
    print()
    print("## 3. Per model")
    print()
    group_table("Turns and cost after green per model", "model", sessions, "strict")
    print()
    print("## 4. Totals over all eval")
    print()
    print("| sessions | reached green | turns after green (sum) | median | p90 | total turns |"
          " turns after green (% of turns) | cost after green ($) | total cost ($) |"
          " cost after green (% of total) |")
    print("| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    print("| %d | %d | %d | %s | %s | %d | %.1f | %.4f | %.4f | %.1f |"
          % (len(sessions), len(green), sum(after), med, p90, turns, impact.pct(sum(after), turns),
             ca, ct, impact.pct(ca, ct)))
    print()
    print("## 5. What the turns after green do")
    print()
    make_check = sum(1 for s in green if "make check" in s["green_cmd"])
    go_test = sum(1 for s in green if "go test" in s["green_cmd"])
    print("First green command: %d sessions `make check`, %d sessions `go test`"
          " (a command can hold both)." % (make_check, go_test))
    print()
    mix, mix_sess = collections.Counter(), collections.defaultdict(set)
    for s in green:
        for _, name, _ in s["strict"]["after"]:
            mix[name] += 1
            mix_sess[name].add(s["id"])
    print("Tool calls after green:")
    print()
    print("| tool | calls after green | sessions |")
    print("| --- | ---: | ---: |")
    for name, n in mix.most_common():
        print("| %s | %d | %d |" % (name, n, len(mix_sess[name])))
    print()
    recheck = [s for s in green if s["strict"]["recheck"]]
    edits = [s for s in green if s["strict"]["edits"]]
    edits_recheck = [s for s in edits if s["strict"]["recheck"]]
    print("| after green | sessions |")
    print("| --- | ---: |")
    print("| reached green | %d |" % len(green))
    print("| re-ran make check / go test | %d |" % len(recheck))
    print("| of those, last check red | %d |" % sum(1 for s in recheck if s["strict"]["red"]))
    print("| edited or wrote | %d |" % len(edits))
    print("| of those, re-ran the check | %d |" % len(edits_recheck))
    print("| of those, last check red | %d |" % sum(1 for s in edits if s["strict"]["red"]))
    print("| wrote a file with bash (sed -i, heredoc or tee, heuristic) | %d |"
          % sum(1 for s in green if s["strict"]["bash_write"]))
    print("| last check red (any session) | %d |" % sum(1 for s in green if s["strict"]["red"]))
    print()
    print("Sessions whose last check is red:")
    print()
    print("| session | scenario | model | turns after green | edited or wrote after green |")
    print("| --- | --- | --- | ---: | --- |")
    for s in sorted([s for s in green if s["strict"]["red"]], key=lambda s: s["id"]):
        print("| `%s` | %s | %s | %d | %s |"
              % (s["id"], s["scenario"], s["model"], s["strict"]["turns_after"],
                 "yes" if s["strict"]["edits"] else "no"))
    print()
    print("## 6. Excerpts")
    print()
    for s in sorted(green, key=lambda s: -s["strict"]["turns_after"])[:5]:
        print("- `%s` %s / %s: %d turns after green"
              % (s["id"], s["scenario"], s["model"], s["strict"]["turns_after"]))
        for t, name, inp in s["strict"]["after"][:10]:
            print("  - T%d %s: %s" % (t, name, brief(name, inp)))
        if len(s["strict"]["after"]) > 10:
            print("  - ... (+%d more calls)" % (len(s["strict"]["after"]) - 10))


main()
