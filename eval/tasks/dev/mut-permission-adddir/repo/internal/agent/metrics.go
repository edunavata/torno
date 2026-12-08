package agent

import "time"

// ToolStat is what one tool did in a Run: the calls it was given and how many
// of their results reported an error.
type ToolStat struct {
	Calls  int `json:"calls"`
	Errors int `json:"errors"`
}

// Metrics is what a Run counted about itself for its consumer to report: the
// wall time spent waiting on the model and running tools, the tool calls and
// their errors by tool, the provider retries, the model a fallback switched to
// and whether the budget note was sent. The zero value is a Run that did none
// of it.
type Metrics struct {
	ModelMS    int64
	ToolMS     int64
	ToolCalls  int
	ToolErrors int
	ByTool     map[string]ToolStat
	Retries    int
	Fallback   string // the model a fallback switched to; "" when none
	BudgetNote bool   // the budget note rode on a tool result
}

// runCounts tallies what one Run did: for the end record, the tool results that
// failed, the calls the permission engine refused and the compactions it made;
// for the metrics of TurnEnd, the time spent on the model and on the tools, the
// calls by tool, the retries, the fallback model and the budget note. It lives
// for one Run.
type runCounts struct {
	denials     int
	toolErrors  int
	compactions int
	modelMS     int64
	toolMS      int64
	toolCalls   int
	byTool      map[string]ToolStat
	retries     int
	fallback    string
	budgetNote  bool
}

// modelWait adds the wall time one attempt of a turn spent waiting on the model:
// from the request going out to the end of its stream. The backoff between two
// attempts is not model time, and neither is a compaction summary: it is not a
// turn.
func (c *runCounts) modelWait(d time.Duration) { c.modelMS += d.Milliseconds() }

// tool records one executed tool call: how long it took, which tool it was and
// whether its result was an error. A denied or malformed call counts too: its
// result is an error like any other.
func (c *runCounts) tool(name string, d time.Duration, isError bool) {
	c.toolMS += d.Milliseconds()
	c.toolCalls++
	if c.byTool == nil {
		c.byTool = make(map[string]ToolStat)
	}
	s := c.byTool[name]
	s.Calls++
	if isError {
		c.toolErrors++
		s.Errors++
	}
	c.byTool[name] = s
}

// report is the metrics of the Run, as TurnEnd carries them. ByTool stays nil
// for a Run that called no tool: the consumer writing an object owns that shape.
func (c *runCounts) report() Metrics {
	return Metrics{
		ModelMS: c.modelMS, ToolMS: c.toolMS,
		ToolCalls: c.toolCalls, ToolErrors: c.toolErrors, ByTool: c.byTool,
		Retries: c.retries, Fallback: c.fallback, BudgetNote: c.budgetNote,
	}
}
