// Package calc evaluates arithmetic expressions over float64.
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
// of the problem.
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

// Eval evaluates src with env.
//
// TODO: it folds the operators from left to right, so there is no precedence;
// it has no parentheses, no unary minus, no ^, no variables and no functions,
// and it reports a problem with the wrong position or no position at all.
func Eval(src string, env Env) (float64, error) {
	lex := lexer{src: src}
	tok := lex.next()
	if tok.kind != tNum {
		return 0, &SyntaxError{Pos: tok.pos, Msg: "expected a number"}
	}
	acc, err := strconv.ParseFloat(tok.text, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: literal %s", ErrDomain, tok.text)
	}
	for {
		op := lex.next()
		if op.kind == tEOF {
			return acc, nil
		}
		rhs := lex.next()
		if op.kind != tOp || rhs.kind != tNum {
			return 0, &SyntaxError{Pos: op.pos, Msg: "expected an operator and a number"}
		}
		b, err := strconv.ParseFloat(rhs.text, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: literal %s", ErrDomain, rhs.text)
		}
		switch op.text {
		case "+":
			acc += b
		case "-":
			acc -= b
		case "*":
			acc *= b
		case "/":
			acc /= b
		case "%":
			acc = math.Mod(acc, b)
		default:
			return 0, &SyntaxError{Pos: op.pos, Msg: "unknown operator " + op.text}
		}
	}
}
