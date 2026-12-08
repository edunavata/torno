package watch

import (
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// evalGap is how long a gap between two torno-eval runs still reads as one
// batch.
const evalGap = 2 * time.Minute

// evalDir and taskDir match the base names of the temporary working directories
// an eval batch and a task worktree use.
var (
	evalDir = regexp.MustCompile(`^torno-eval-\d+$`)
	taskDir = regexp.MustCompile(`^torno-t\d+$`)
)

// group is one group of sessions shown under a header line.
type group struct {
	kind     string // "eval" or "task"
	name     string // task name, e.g. "t196"; empty for an eval batch
	sessions []Session
}

// newest is the most recent modification time of the group.
func (g *group) newest() time.Time {
	var t time.Time
	for _, s := range g.sessions {
		if s.Modified.After(t) {
			t = s.Modified
		}
	}
	return t
}

// cost is what the whole group cost.
func (g *group) cost() float64 {
	var cost float64
	for _, s := range g.sessions {
		cost += s.CostUSD
	}
	return cost
}

// reasons counts the end reasons of the group, most frequent first, so a batch
// shows "8 stop, 4 max_turns" instead of guessing pass or fail.
func (g *group) reasons() string {
	counts := map[string]int{}
	for _, s := range g.sessions {
		r := s.EndReason
		if r == "" {
			r = "unknown"
		}
		counts[r]++
	}
	names := make([]string, 0, len(counts))
	for r := range counts {
		names = append(names, r)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	parts := make([]string, len(names))
	for i, r := range names {
		parts[i] = fmt.Sprintf("%d %s", counts[r], r)
	}
	return strings.Join(parts, ", ")
}

// header is the line that opens a group.
func (g *group) header() string {
	if g.kind == "task" {
		return "task " + g.name
	}
	return fmt.Sprintf("eval batch, %d runs, %s, $%.4f", len(g.sessions), g.reasons(), g.cost())
}

// listRow is one line of the human listing: a group header, or a row of cells.
type listRow struct {
	header string
	cells  []string
	active bool
}

// listHuman writes the human listing: a header row, the active sessions, the
// groups, the ungrouped sessions and a footer.
func listHuman(w io.Writer, sessions []Session, opt Options) error {
	now, home := opt.now(), opt.home()
	active, rest := splitActive(sessions)
	groups, ungrouped := []*group(nil), rest
	if !opt.Flat {
		groups, ungrouped = groupSessions(rest)
	}

	p := painter{color: opt.Color}
	var rows []listRow
	for _, s := range active {
		rows = append(rows, listRow{cells: rowCells(s, opt, home, now), active: true})
	}
	for _, g := range groups {
		rows = append(rows, listRow{header: g.header()})
		for _, s := range g.sessions {
			rows = append(rows, listRow{cells: rowCells(s, opt, home, now)})
		}
	}
	for _, s := range ungrouped {
		rows = append(rows, listRow{cells: rowCells(s, opt, home, now)})
	}

	head := headerRow(opt)
	widths := columnWidths(head, rows)
	var b strings.Builder
	writeRow(&b, p, head, widths, false)
	for _, r := range rows {
		if r.header != "" {
			b.WriteString(r.header)
			b.WriteByte('\n')
			continue
		}
		writeRow(&b, p, r.cells, widths, r.active)
	}
	b.WriteString(footer(len(sessions), len(active), totalCost(sessions)))
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write listing: %w", err)
	}
	return nil
}

// splitActive splits the sessions, which are newest first, into the active ones
// and the rest, keeping the order.
func splitActive(sessions []Session) (active, rest []Session) {
	for _, s := range sessions {
		if s.Active {
			active = append(active, s)
			continue
		}
		rest = append(rest, s)
	}
	return active, rest
}

// groupSessions splits the non-active sessions into the groups to show and the
// ungrouped rest. Eval runs chain by start time, task worktrees by cwd base
// name, and the groups are shown newest first.
func groupSessions(sessions []Session) (groups []*group, ungrouped []Session) {
	var evals []Session
	byTask := map[string]*group{}
	for _, s := range sessions {
		base := filepath.Base(s.Cwd)
		switch {
		case evalDir.MatchString(base):
			evals = append(evals, s)
		case taskDir.MatchString(base):
			name := strings.TrimPrefix(base, "torno-")
			g := byTask[name]
			if g == nil {
				g = &group{kind: "task", name: name}
				byTask[name] = g
			}
			g.sessions = append(g.sessions, s)
		default:
			ungrouped = append(ungrouped, s)
		}
	}

	// A gap longer than evalGap starts a new eval batch.
	sort.SliceStable(evals, func(i, j int) bool { return startOf(evals[i]).Before(startOf(evals[j])) })
	for _, s := range evals {
		n := len(groups) - 1
		if n < 0 || startOf(s).Sub(startOf(groups[n].sessions[len(groups[n].sessions)-1])) > evalGap {
			groups = append(groups, &group{kind: "eval"})
			n = len(groups) - 1
		}
		groups[n].sessions = append(groups[n].sessions, s)
	}
	for _, g := range byTask {
		sort.SliceStable(g.sessions, func(i, j int) bool {
			return startOf(g.sessions[i]).Before(startOf(g.sessions[j]))
		})
		groups = append(groups, g)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].newest().Equal(groups[j].newest()) {
			return groups[i].name < groups[j].name
		}
		return groups[i].newest().After(groups[j].newest())
	})
	return groups, ungrouped
}

// startOf is when a session started: its first timed line, or its file
// modification time when it has none.
func startOf(s Session) time.Time {
	if !s.Started.IsZero() {
		return s.Started
	}
	return s.Modified
}

// headerRow is the column header of the listing.
func headerRow(opt Options) []string {
	head := []string{"STATE", "ID", "AGE", "MODEL"}
	if opt.Wide {
		head = append(head, "CWD")
	}
	return append(head, "TITLE", "TURNS", "COST", "END")
}

// rowCells is one session row.
func rowCells(s Session, opt Options, home string, now time.Time) []string {
	state := "done"
	switch {
	case s.Active:
		state = "ACTIVE"
	case !s.Known:
		state = "?"
	}
	cells := []string{state, s.ID, age(now.Sub(s.Modified)), shortModel(s.Model)}
	if opt.Wide {
		cells = append(cells, shortenPath(s.Cwd, home))
	}
	return append(cells, s.Title, strconv.Itoa(s.Turns), fmt.Sprintf("$%.4f", s.CostUSD), endCell(s))
}

// columnWidths is the width of every column: the widest of the header and the
// data cells, in runes.
func columnWidths(head []string, rows []listRow) []int {
	widths := make([]int, len(head))
	for i, h := range head {
		widths[i] = utf8.RuneCountInString(h)
	}
	for _, r := range rows {
		for i, c := range r.cells {
			if n := utf8.RuneCountInString(c); i < len(widths) && n > widths[i] {
				widths[i] = n
			}
		}
	}
	return widths
}

// writeRow writes one padded row with single spaces between the columns. The
// active state is highlighted; only the last column keeps no trailing padding.
func writeRow(b *strings.Builder, p painter, cells []string, widths []int, active bool) {
	for i, c := range cells {
		out := c
		if active && i == 0 {
			out = p.boldGreen(c)
		}
		b.WriteString(out)
		if i < len(cells)-1 {
			b.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(c)+1))
		}
	}
	b.WriteByte('\n')
}

// totalCost sums what the shown sessions cost.
func totalCost(sessions []Session) float64 {
	var cost float64
	for _, s := range sessions {
		cost += s.CostUSD
	}
	return cost
}

// footer is the closing line: how many sessions were shown, how many of them
// are active and what they cost in all.
func footer(n, active int, cost float64) string {
	plural := "s"
	if n == 1 {
		plural = ""
	}
	return fmt.Sprintf("%d session%s, %d active, $%.4f\n", n, plural, active, cost)
}
