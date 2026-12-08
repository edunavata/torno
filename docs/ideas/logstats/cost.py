# cost.py: cost per verified task from torno-eval result files (T189). Each input line is one
# run: {"model": ..., "scenario": ..., "pass": bool, "turns": int, "cost_usd": float, ...}
# (see internal/eval). The key metric is cost per PASSED run, total cost / passed: what one
# verified task really costs in model spend.
# Run from the repository root:
#   python3 -I docs/ideas/logstats/cost.py <t162-*.jsonl>...
#   python3 -I docs/ideas/logstats/cost.py --by-scenario <t162-*.jsonl>...
# Rows without a numeric cost_usd are counted (column "missing cost") and cost 0, not dropped.
import collections
import json
import statistics
import sys

USAGE = "usage: cost.py [--by-scenario] <torno-eval result .jsonl>..."
# The metric columns, shared by both tables. Only the leading key columns change.
COLS = "runs | passed | pass rate | total cost ($) | cost per run ($) | cost per passed run ($)" \
       " | median turns | missing cost"
RULE = "---: | ---: | ---: | ---: | ---: | ---: | ---: | ---:"


def load(paths):
    """All result rows from the given files; blank and unparsable lines are skipped."""
    rows = []
    for p in paths:
        for line in open(p):
            line = line.strip()
            if not line:
                continue
            try:
                rows.append(json.loads(line))
            except ValueError:
                continue
    return rows


def row_cost(r):
    """(cost, missing): the row's cost_usd, or (0.0, True) when absent or not a number."""
    c = r.get("cost_usd")
    if isinstance(c, bool) or not isinstance(c, (int, float)):
        return 0.0, True
    return float(c), False


def median(xs):
    if not xs:
        return "-"
    m = statistics.median(xs)
    return "%d" % m if float(m).is_integer() else "%.1f" % m


def group(rows):
    """The metrics of one model (or one model in one scenario)."""
    n = len(rows)
    passed = sum(1 for r in rows if r.get("pass"))
    total, missing = 0.0, 0
    for r in rows:
        c, m = row_cost(r)
        total += c
        missing += m
    turns = [r["turns"] for r in rows if isinstance(r.get("turns"), int)]
    return dict(
        runs=n, passed=passed,
        rate=(100.0 * passed / n) if n else 0.0,
        total=total,
        per_run=(total / n) if n else 0.0,
        per_passed=(total / passed) if passed else None,  # the key metric
        turns=median(turns), missing=missing,
    )


def emit(keys, pairs):
    """One pipe table: keys are the leading column names, pairs (labels, metrics)."""
    print("| %s | %s |" % (" | ".join(keys), COLS))
    print("| %s | %s |" % (" | ".join("---" for _ in keys), RULE))
    for labels, d in pairs:
        per = "%.4f" % d["per_passed"] if d["per_passed"] is not None else "-"
        print("| %s | %d | %d | %.1f%% | %.4f | %.4f | %s | %s | %d |" % (
            " | ".join(labels), d["runs"], d["passed"], d["rate"],
            d["total"], d["per_run"], per, d["turns"], d["missing"]))


def by_model(rows):
    by = collections.defaultdict(list)
    for r in rows:
        by[str(r.get("model", "?"))].append(r)
    return [((m,), group(by[m])) for m in sorted(by)]


def by_scenario(rows):
    s = collections.defaultdict(lambda: collections.defaultdict(list))
    for r in rows:
        s[str(r.get("scenario", "?"))][str(r.get("model", "?"))].append(r)
    return [((sc, m), group(s[sc][m])) for sc in sorted(s) for m in sorted(s[sc])]  # labels are tuples


def main(argv):
    if "-h" in argv or "--help" in argv:
        print(USAGE)
        return 0
    paths = [a for a in argv if not a.startswith("-")]
    if not paths:
        print(USAGE)
        return 2
    rows = load(paths)
    print("result rows: %d from %d file(s)" % (len(rows), len(paths)))
    print()
    print("== per model ==")
    emit(["model"], by_model(rows))
    if "--by-scenario" in argv:
        print()
        print("== per scenario ==")
        emit(["scenario", "model"], by_scenario(rows))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
