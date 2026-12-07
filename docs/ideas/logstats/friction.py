# friction.py measures the friction-milestone (F) before/after comparison for T163: the AFTER eval
# period of polish-impact.md (the pre-F baseline) against the FRICTION sessions of the T162
# re-eval (the post-F state). It reuses impact.py for the period, source, snapshot, normalisation,
# denial and error-class helpers, and aftergreen.py for the strict green rule.
# Run from the repository root: python3 -I docs/ideas/logstats/friction.py <t162-*.jsonl>...
# The result files are the rows of the re-eval: {"model": alias, "pass": bool, "turns": int,
# "cost_usd": float, "session_path": ...}. Rows with turns == 0 are setup failures and are skipped.
import collections
import contextlib
import io
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
sys.dont_write_bytecode = True  # a rerun must not leave __pycache__ in the checkout

with contextlib.redirect_stdout(io.StringIO()):
    import impact  # period, source, SNAPSHOT, GREEN, norm, denial, errclass, pct, near_rank
    import aftergreen  # vacuous_kind, green_index (strict rule)

import load  # rows: [(path, [record, ...])]

MODELS = ("deepseek/deepseek-v4.1-flash", "z-ai/glm-5.3-flash")  # the two models in both periods
ALL = "all models"
# The AFTER period is the baseline of polish-impact.md. The log directory kept receiving records
# after that doc was written; its snapshot line also pins the newest first record at 19:37:17Z, and
# freezing the session set there reproduces §1's 356 sessions and §7's error classes exactly.
BASELINE_NEWEST = "2026-12-07T19:37:17"
WS_OK = "whitespace-tolerant match"  # edit result of a tolerant match (T156)
OUTSIDE = "outside the working directory"  # denial reason of a write outside the cwd
EDIT_TOOLS = ("edit", "write")
TMP_PATH = "/tmp"  # a bash "No such file or directory" naming this prefix (vanished scratch)


def call_path(inp):
    """The file a tool call points at: the path (or file) field, or ""."""
    return str((inp or {}).get("path") or (inp or {}).get("file") or "")


def norm_path(cwd, p):
    """A stable key for a file path: absolute (relative to the session cwd), normalised."""
    if not p:
        return ""
    return os.path.normpath(p if os.path.isabs(p) else os.path.join(cwd, p))


def new():
    return dict(
        sess=0, tools=0, turns=0,
        den=0, den_write=0, err=0,
        cls=collections.Counter(), ws_ok=0, bash_nosuch_tmp=0,
        osf=0, osf_next=0, osf_ok=0,
        rbw=0, rbw_direct=0, rbw_read=0, rbw_other=0, rbw_none=0,
        green_sess=0, turns_after=0, after_list=[],
    )


def add(d, e):
    for k in ("sess", "tools", "turns", "den", "den_write", "err", "ws_ok", "bash_nosuch_tmp",
              "osf", "osf_next", "osf_ok", "rbw", "rbw_direct", "rbw_read", "rbw_other",
              "rbw_none", "green_sess", "turns_after"):
        d[k] += e[k]
    d["cls"].update(e["cls"])
    d["after_list"] += e["after_list"]


def analyze(msgs, cwd):
    """One session's friction counters: tool calls, denials, error classes and retry behaviour."""
    d = new()
    calls = {}
    order = []  # [call, tool result] in result order
    for m in msgs:
        if m["role"] == "assistant":
            for c in m.get("tool_calls") or []:
                calls[c["id"]] = c
        elif m["role"] == "tool":
            order.append((calls.get(m.get("tool_call_id")), m))
    d["tools"] = len(order)
    d["turns"] = sum(1 for m in msgs if m["role"] == "assistant")
    paths = [norm_path(cwd, call_path((c or {}).get("input"))) for c, _ in order]
    names = [(c or {}).get("name", "?") for c, _ in order]
    errors = []
    for i, (call, m) in enumerate(order):
        dn = impact.denial(m)
        if dn:
            d["den"] += 1
            if dn[1].startswith("path is ") and OUTSIDE in dn[1]:
                d["den_write"] += 1
            continue
        text = m.get("content") or ""
        if not m.get("is_error"):
            if WS_OK in text:
                d["ws_ok"] += 1
            continue
        d["err"] += 1
        d["cls"][impact.errclass(text)] += 1
        # a bash "No such file or directory" naming a /tmp path on the same line
        if names[i] == "bash" and any("o such file" in ln and TMP_PATH in ln
                                      for ln in text.split("\n")):
            d["bash_nosuch_tmp"] += 1
        errors.append((i, impact.errclass(text)))
    # old_string not found: the next edit of the same file, and whether it succeeds.
    for i, k in errors:
        if k != "old_string not found" or not paths[i]:
            continue
        d["osf"] += 1
        for j in range(i + 1, len(order)):
            if names[j] == "edit" and paths[j] == paths[i]:
                d["osf_next"] += 1
                if not order[j][1].get("is_error"):
                    d["osf_ok"] += 1
                break
    # read-before-write: directly followed by a successful edit/write of the same file, with or
    # without a read in between.
    for i, k in errors:
        if k != "read-before-write" or not paths[i]:
            continue
        d["rbw"] += 1
        seen_read, found = False, False
        for j in range(i + 1, len(order)):
            if names[j] == "read" and paths[j] == paths[i]:
                seen_read = True
            if names[j] in EDIT_TOOLS and paths[j] == paths[i]:
                found = True
                if seen_read:
                    d["rbw_read"] += 1
                elif not order[j][1].get("is_error"):
                    d["rbw_direct"] += 1
                else:
                    d["rbw_other"] += 1
                break
        if not found:
            d["rbw_none"] += 1
    # strict turns after the first green check (aftergreen's rule)
    idx, _ = aftergreen.green_index(msgs, strict=True)
    if idx >= 0:
        d["green_sess"] = 1
        d["turns_after"] = sum(1 for m in msgs[idx + 1:] if m["role"] == "assistant")
        d["after_list"] = [d["turns_after"]]
    return d


def session_meta(lines):
    """(full model name, cwd) from a session's meta record."""
    meta = lines[0].get("data") or {}
    return meta.get("model") or "?", meta.get("cwd") or ""


def after_sessions():
    """The AFTER eval sessions of the snapshot, frozen at the doc's newest first record."""
    out = collections.defaultdict(list)
    loose = 0
    for path, lines in load.rows:
        if impact.source(path) != "eval":
            continue
        L = [r for r in lines if r.get("time", "") < impact.SNAPSHOT]
        if not L or L[0].get("type") != "meta" or impact.period(L[0]["time"]) != "AFTER":
            continue
        if L[0]["time"] >= BASELINE_NEWEST:
            loose += 1
            continue
        model, cwd = session_meta(L)
        msgs = [x["data"] for x in L if x["type"] == "message"]
        out[model].append(analyze(msgs, cwd))
    return out, loose


def friction_sessions(result_files):
    """The FRICTION sessions of the T162 result files: {full model: [stats]}, alias, rows."""
    rows, seen = {}, {}
    for fn in result_files:
        for l in open(fn):
            if not l.strip():
                continue
            r = json.loads(l)
            if r.get("turns", 0) == 0:  # setup failure
                continue
            rows.setdefault(r["session_path"], r)
    alias = {}
    out = collections.defaultdict(list)
    for path, r in rows.items():
        with open(path) as f:
            lines = [json.loads(l) for l in f if l.strip()]
        model, cwd = session_meta(lines)
        alias[r["model"]] = model
        msgs = [x["data"] for x in lines if x["type"] == "message"]
        out[model].append(analyze(msgs, cwd))
    return out, alias, rows


def group(sessions):
    """Sum one model's sessions; group() also feeds the all-models row."""
    d = new()
    for e in sessions:
        d["sess"] += 1
        add(d, e)
    return d


def rate(n, d):
    return "%.2f" % impact.pct(n, d["tools"])


def table_size(rows):
    print("| period | model | sessions | tool calls | denials | /100 tool calls | writes outside cwd |"
          " errors | /100 tool calls |")
    print("| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for label, m, d in rows:
        print("| %s | %s | %d | %d | %d | %s | %d | %d | %s |" % (
            label, m, d["sess"], d["tools"], d["den"], rate(d["den"], d),
            d["den_write"], d["err"], rate(d["err"], d)))


def table_classes(rows):
    print("| period | model | old_string not found | read-before-write | changed on disk |"
          " bash no such file (tmp) | whitespace-tolerant edits |")
    print("| --- | --- | ---: | ---: | ---: | ---: | ---: |")
    for label, m, d in rows:
        print("| %s | %s | %d (%s) | %d (%s) | %d (%s) | %d (%s) | %d (%s) |" % (
            label, m, d["cls"]["old_string not found"], rate(d["cls"]["old_string not found"], d),
            d["cls"]["read-before-write"], rate(d["cls"]["read-before-write"], d),
            d["cls"]["changed on disk"], rate(d["cls"]["changed on disk"], d),
            d["bash_nosuch_tmp"], rate(d["bash_nosuch_tmp"], d),
            d["ws_ok"], rate(d["ws_ok"], d)))


def table_retry(rows):
    print("| period | model | old_string errors | next edit, same file | of those, succeeded |"
          " read-before-write errors | succeeded without a read | needed a read first |"
          " retried, failed | no further edit/write |")
    print("| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for label, m, d in rows:
        share = "%.1f%%" % impact.pct(d["osf_ok"], d["osf_next"]) if d["osf_next"] else "-"
        print("| %s | %s | %d | %d | %s | %d | %d | %d | %d | %d |" % (
            label, m, d["osf"], d["osf_next"], share, d["rbw"], d["rbw_direct"],
            d["rbw_read"], d["rbw_other"], d["rbw_none"]))


def table_green(rows):
    print("| period | model | sessions | reached green | turns | turns after green |"
          " % turns after green | median | p90 |")
    print("| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for label, m, d in rows:
        med = impact.near_rank(d["after_list"], 0.5) if d["after_list"] else "-"
        p90 = impact.near_rank(d["after_list"], 0.9) if d["after_list"] else "-"
        print("| %s | %s | %d | %d (%.1f%%) | %d | %d | %.1f | %s | %s |" % (
            label, m, d["sess"], d["green_sess"], impact.pct(d["green_sess"], d["sess"]),
            d["turns"], d["turns_after"], impact.pct(d["turns_after"], d["turns"]), med, p90))


def table_results(rows, alias):
    """Pass rate and cost per passed run from the re-eval result files, per model alias."""
    by = collections.defaultdict(list)
    for r in rows.values():
        by[r["model"]].append(r)
    print("| model | full name | runs | passed | pass rate | total cost ($) | cost per passed run ($) |")
    print("| --- | --- | ---: | ---: | ---: | ---: | ---: |")
    full = dict(alias)
    for m, rs in sorted(by.items()):
        passed = [r for r in rs if r["pass"]]
        cost = sum(r["cost_usd"] for r in rs)
        per = cost / len(passed) if passed else 0.0
        print("| %s | %s | %d | %d | %.1f%% | %.4f | %.4f |" % (
            m, full.get(m, "?"), len(rs), len(passed), impact.pct(len(passed), len(rs)), cost, per))


def main():
    if len(sys.argv) < 2:
        print(__doc__ or "usage: friction.py <t162-*.jsonl>...")
        sys.exit(2)
    after, loose = after_sessions()
    friction, alias, rows = friction_sessions(sys.argv[1:])
    print("## friction.py: AFTER (pre-F) versus FRICTION (T162 re-eval, post-F)")
    print()
    print("AFTER eval sessions: %d (the snapshot alone selects %d more, born at or after %s)"
          % (sum(len(v) for v in after.values()), loose, BASELINE_NEWEST))
    print("FRICTION sessions: %d" % sum(len(v) for v in friction.values()))
    print("model aliases in the re-eval result files: %s" % dict(sorted(alias.items())))
    print()
    for label, src in (("AFTER", after), ("FRICTION", friction)):
        print("### %s" % label)
        print()
        grouped = collections.OrderedDict()
        for m in MODELS:
            grouped[m] = group(src.get(m, []))
        grouped[ALL] = group([e for v in src.values() for e in v])
        table_rows = [(label, m, d) for m, d in grouped.items()]
        table_size(table_rows)
        print()
        table_classes(table_rows)
        print()
        table_retry(table_rows)
        print()
        table_green(table_rows)
        print()
    print("### Pass rate and cost per passed run (re-eval result files)")
    print()
    table_results(rows, alias)


main()
