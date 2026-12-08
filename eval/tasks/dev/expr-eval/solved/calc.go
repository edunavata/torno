// Package calc evaluates arithmetic expressions over float64.
// torno-eval-canary-0daa32c8-b65f-4b8e-ae77-deb745e03e63
package calc

import (
	"errors"
	"fmt"
	"math"
	"strconv"
)

// Sentinel errors of the evaluation; Eval wraps them with the detail.
var (
	ErrDivZero   = errors.New("calc: division by zero")
	ErrUndefined = errors.New("calc: undefined name")
	ErrArity     = errors.New("calc: wrong number of arguments")
	ErrDomain    = errors.New("calc: result is not a finite number")
)

// SyntaxError reports text that is not an expression. Pos is the byte offset
// of the first token that cannot continue a valid expression, or len(src) at
// the end of the source.
type SyntaxError struct {
	Pos int
	Msg string
}

// Error implements error.
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("calc: syntax error at %d: %s", e.Pos, e.Msg)
}

// Env gives the value of the variables of an expression. A nil Env has none.
type Env map[string]float64

// node is one node of the parsed expression. op is "num", "var", "call",
// "neg", "pos" or a binary operator; text holds the literal or the name.
type node struct {
	op   string
	text string
	args []*node
}

// parser is a recursive descent parser with one token of lookahead.
type parser struct {
	lex lexer
	tok token
}

func (p *parser) advance() { p.tok = p.lex.next() }

func (p *parser) fail(msg string) error {
	return &SyntaxError{Pos: p.tok.pos, Msg: msg}
}

func (p *parser) is(op string) bool { return p.tok.kind == tOp && p.tok.text == op }

func (p *parser) expr() (*node, error) {
	left, err := p.term()
	if err != nil {
		return nil, err
	}
	for p.is("+") || p.is("-") {
		op := p.tok.text
		p.advance()
		right, err := p.term()
		if err != nil {
			return nil, err
		}
		left = &node{op: op, args: []*node{left, right}}
	}
	return left, nil
}

func (p *parser) term() (*node, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	for p.is("*") || p.is("/") || p.is("%") {
		op := p.tok.text
		p.advance()
		right, err := p.unary()
		if err != nil {
			return nil, err
		}
		left = &node{op: op, args: []*node{left, right}}
	}
	return left, nil
}

// unary binds looser than ^, so -2^2 is -(2^2).
func (p *parser) unary() (*node, error) {
	if p.is("-") || p.is("+") {
		op := "neg"
		if p.tok.text == "+" {
			op = "pos"
		}
		p.advance()
		arg, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &node{op: op, args: []*node{arg}}, nil
	}
	return p.power()
}

// power is right associative and its exponent may carry a sign.
func (p *parser) power() (*node, error) {
	base, err := p.atom()
	if err != nil {
		return nil, err
	}
	if !p.is("^") {
		return base, nil
	}
	p.advance()
	exp, err := p.unary()
	if err != nil {
		return nil, err
	}
	return &node{op: "^", args: []*node{base, exp}}, nil
}

func (p *parser) atom() (*node, error) {
	switch {
	case p.tok.kind == tNum:
		n := &node{op: "num", text: p.tok.text}
		p.advance()
		return n, nil
	case p.tok.kind == tName:
		name := p.tok.text
		p.advance()
		if !p.is("(") {
			return &node{op: "var", text: name}, nil
		}
		p.advance()
		call := &node{op: "call", text: name}
		if p.is(")") {
			p.advance()
			return call, nil
		}
		for {
			arg, err := p.expr()
			if err != nil {
				return nil, err
			}
			call.args = append(call.args, arg)
			if p.is(",") {
				p.advance()
				continue
			}
			if !p.is(")") {
				return nil, p.fail("expected , or )")
			}
			p.advance()
			return call, nil
		}
	case p.is("("):
		p.advance()
		inner, err := p.expr()
		if err != nil {
			return nil, err
		}
		if !p.is(")") {
			return nil, p.fail("expected )")
		}
		p.advance()
		return inner, nil
	}
	return nil, p.fail("expected an operand")
}

// finite returns v, or an error wrapping ErrDomain when it is not a number.
func finite(v float64, what string) (float64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%w: %s", ErrDomain, what)
	}
	return v, nil
}

func (n *node) eval(env Env) (float64, error) {
	switch n.op {
	case "num":
		v, err := strconv.ParseFloat(n.text, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: literal %s", ErrDomain, n.text)
		}
		return v, nil
	case "var":
		if v, ok := env[n.text]; ok {
			return v, nil
		}
		switch n.text {
		case "pi":
			return math.Pi, nil
		case "e":
			return math.E, nil
		}
		return 0, fmt.Errorf("%w: variable %q", ErrUndefined, n.text)
	case "call":
		return n.call(env)
	case "neg", "pos":
		v, err := n.args[0].eval(env)
		if err != nil {
			return 0, err
		}
		if n.op == "neg" {
			v = -v
		}
		return v, nil
	}
	a, err := n.args[0].eval(env)
	if err != nil {
		return 0, err
	}
	b, err := n.args[1].eval(env)
	if err != nil {
		return 0, err
	}
	switch n.op {
	case "+":
		return finite(a+b, "sum")
	case "-":
		return finite(a-b, "difference")
	case "*":
		return finite(a*b, "product")
	case "/":
		if b == 0 {
			return 0, fmt.Errorf("%w: quotient", ErrDivZero)
		}
		return finite(a/b, "quotient")
	case "%":
		if b == 0 {
			return 0, fmt.Errorf("%w: remainder", ErrDivZero)
		}
		return finite(math.Mod(a, b), "remainder")
	}
	return finite(math.Pow(a, b), "power")
}

// funcs holds the functions of the language, with the number of arguments each
// takes: max < 0 means any number from min up.
var funcs = map[string]struct {
	min, max int
	fn       func(a []float64) float64
}{
	"abs":   {1, 1, func(a []float64) float64 { return math.Abs(a[0]) }},
	"sqrt":  {1, 1, func(a []float64) float64 { return math.Sqrt(a[0]) }},
	"floor": {1, 1, func(a []float64) float64 { return math.Floor(a[0]) }},
	"ceil":  {1, 1, func(a []float64) float64 { return math.Ceil(a[0]) }},
	"min": {1, -1, func(a []float64) float64 {
		m := a[0]
		for _, v := range a[1:] {
			m = math.Min(m, v)
		}
		return m
	}},
	"max": {1, -1, func(a []float64) float64 {
		m := a[0]
		for _, v := range a[1:] {
			m = math.Max(m, v)
		}
		return m
	}},
}

func (n *node) call(env Env) (float64, error) {
	f, ok := funcs[n.text]
	if !ok {
		return 0, fmt.Errorf("%w: function %q", ErrUndefined, n.text)
	}
	vals := make([]float64, len(n.args))
	for i, arg := range n.args {
		v, err := arg.eval(env)
		if err != nil {
			return 0, err
		}
		vals[i] = v
	}
	if len(vals) < f.min || f.max >= 0 && len(vals) > f.max {
		return 0, fmt.Errorf("%w: %s got %d", ErrArity, n.text, len(vals))
	}
	return finite(f.fn(vals), n.text)
}

// Eval parses src as a whole and then evaluates it with env.
func Eval(src string, env Env) (float64, error) {
	p := &parser{lex: lexer{src: src}}
	p.advance()
	root, err := p.expr()
	if err != nil {
		return 0, err
	}
	if p.tok.kind != tEOF {
		return 0, p.fail("unexpected token " + strconv.Quote(p.tok.text))
	}
	return root.eval(env)
}
