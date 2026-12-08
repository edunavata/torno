#!/usr/bin/env bash
# Hidden checks for the expr-eval scenario.
# torno-eval-canary-0daa32c8-b65f-4b8e-ae77-deb745e03e63
# Runs in the directory that holds the candidate's module.
set -euo pipefail

go build ./...

cat > calc_hidden_test.go <<'EOF'
package calc

import (
	"errors"
	"math"
	"testing"
)

func TestHiddenValues(t *testing.T) {
	env := Env{"x": 3, "y": -2, "half": 0.5, "pi": 3, "min": 7, "abs": 100}
	tests := []struct {
		src  string
		want float64
	}{
		{"1", 1},
		{"  42  ", 42},
		{"1+2*3", 7},
		{"(1+2)*3", 9},
		{"10-4-3", 3},
		{"8/2/2", 2},
		{"2*3%4", 2},
		{"7%4*2", 6},
		{"1+2-3+4", 4},
		{"2*3+4*5", 26},
		{"-7%3", -1},
		{"7%-3", 1},
		{"5.5%2", 1.5},
		{"-2^2", -4},
		{"2^-2", 0.25},
		{"2^3^2", 512},
		{"(2^3)^2", 64},
		{"-2^-2", -0.25},
		{"2^-3^2", math.Pow(2, -9)},
		{"2*-3", -6},
		{"2--3", 5},
		{"--3", 3},
		{"+3", 3},
		{"-+-3", 3},
		{"2^+2", 4},
		{"-(1+2)", -3},
		{"3*-x", -9},
		{"-x^2", -9},
		{"x^2^0.5", math.Pow(3, math.Sqrt(2))},
		{"4^0.5", 2},
		{"0^0", 1},
		{"(-2)^3", -8},
		{"(-2)^2", 4},
		{"2^10", 1024},
		{"12", 12},
		{"1.5", 1.5},
		{".5", 0.5},
		{"1e3", 1000},
		{"2.5E-2", 0.025},
		{"1e+3", 1000},
		{"1e3 + .5", 1000.5},
		{"1.5e1*2", 30},
		{"00012", 12},
		{"1e-999", 0},
		{"x + y", 1},
		{"x*y*half", -3},
		{"2 * e", 2 * math.E},
		{"half", 0.5},
		{"pi", 3},
		{"min", 7},
		{"min + 1", 8},
		{"abs(-2)^2", 4},
		{"abs(-2.5)", 2.5},
		{"abs (-2)", 2},
		{"sqrt(16)", 4},
		{"sqrt(2)*sqrt(2)", math.Sqrt(2) * math.Sqrt(2)},
		{"floor(2.7)", 2},
		{"floor(-2.5)", -3},
		{"ceil(2.1)", 3},
		{"ceil(-2.5)", -2},
		{"min(3)", 3},
		{"min(3, 1, 2)", 1},
		{"max(3, 1, 2)", 3},
		{"max(1, 2*3, min(9, 4))", 6},
		{"max(-1, -2)", -1},
		{"min(1, 2) + max(1, 2)", 3},
		{"abs(abs(-1))", 1},
		{"abs(max(-5, -3))", 3},
		{"2*(3+4)*(5-1)", 56},
		{"((((1))))", 1},
		{"1 +\n\t2 \r\n* 3", 7},
		{"x/y", -1.5},
		{"1/3*3", 1.0 / 3 * 3},
		{"1e308-1e308+1", 1},
	}
	for _, tt := range tests {
		got, err := Eval(tt.src, env)
		if err != nil {
			t.Errorf("Eval(%q) error: %v", tt.src, err)
			continue
		}
		if got != tt.want && math.Abs(got-tt.want) > 1e-12*math.Max(1, math.Abs(tt.want)) {
			t.Errorf("Eval(%q) = %v, want %v", tt.src, got, tt.want)
		}
	}
}

func TestHiddenConstantsAndNames(t *testing.T) {
	tests := []struct {
		src  string
		env  Env
		want float64
	}{
		{"pi", nil, math.Pi},
		{"e", nil, math.E},
		{"pi*2", Env{}, 2 * math.Pi},
		{"pi", Env{"pi": 3}, 3},
		{"e + 1", Env{"e": 1}, 2},
		{"x_1 + _y2", Env{"x_1": 1, "_y2": 5}, 6},
		{"Pi", Env{"Pi": 9}, 9},
		{"min", Env{"min": 4}, 4},
		{"abs(-1)", Env{"abs": 5}, 1},
		{"max(1,2)+max", Env{"max": 10}, 12},
	}
	for _, tt := range tests {
		got, err := Eval(tt.src, tt.env)
		if err != nil || math.Abs(got-tt.want) > 1e-12 {
			t.Errorf("Eval(%q) = %v, %v; want %v", tt.src, got, err, tt.want)
		}
	}
}

func TestHiddenSyntaxPositions(t *testing.T) {
	tests := []struct {
		src string
		pos int
	}{
		{"", 0},
		{"   ", 3},
		{"\n", 1},
		{"1 +", 3},
		{"1 + ", 4},
		{"1 2", 2},
		{"1.5.2", 3},
		{"2e", 1},
		{"2e+", 1},
		{"1e3e", 3},
		{"2x", 1},
		{"2 x", 2},
		{"5.", 1},
		{"1 $ 2", 2},
		{"1 2 $", 2},
		{"$", 0},
		{"  $", 2},
		{"1 + #", 4},
		{"1 + é", 4},
		{")", 0},
		{"1)", 1},
		{"()", 1},
		{"(1+2", 4},
		{"((1)", 4},
		{"(1))", 3},
		{"min(1,)", 6},
		{"min(1,,2)", 6},
		{"min(1 2)", 6},
		{"min(1", 5},
		{"min(", 4},
		{"f(", 2},
		{"f(1;2)", 3},
		{"*1", 0},
		{"1 * * 2", 4},
		{"1 + * 2", 4},
		{"1 / / 2", 4},
		{"2 ^", 3},
		{"^2", 0},
		{"2 ^ ^ 2", 4},
		{"- ", 2},
		{"-", 1},
		{"1 - - ", 6},
		{"(", 1},
		{",", 0},
		{"1, 2", 1},
		{"1 (2)", 2},
		{"x (2) (3)", 6},
		{"2 pi", 2},
		{"pi pi", 3},
		{"(1) (2)", 4},
		{"1 +\n\n  )", 7},
		{"max(1, (2)", 10},
		{"max(1, (2 3))", 10},
		{"1.", 1},
		{".", 0},
		{"1..2", 1},
		{".5.", 2},
	}
	for _, tt := range tests {
		got, err := Eval(tt.src, Env{"x": 1, "pi": 3})
		var se *SyntaxError
		if !errors.As(err, &se) {
			t.Errorf("Eval(%q) = %v, %v; want a *SyntaxError at %d", tt.src, got, err, tt.pos)
			continue
		}
		if se.Pos != tt.pos {
			t.Errorf("Eval(%q) syntax error at %d, want %d (%v)", tt.src, se.Pos, tt.pos, err)
		}
		if got != 0 {
			t.Errorf("Eval(%q) returned %v with an error, want 0", tt.src, got)
		}
	}
}

func TestHiddenSyntaxBeforeEvaluation(t *testing.T) {
	for _, src := range []string{
		"1/0 +",
		"1/0 2",
		"1/0 + )",
		"undefined + 1 +",
		"sqrt(-1) $",
		"sqrt(1, 2) +",
		"nosuch(1) 2",
		"1e999 *",
		"(2^2000) (1)",
		"min() +",
	} {
		_, err := Eval(src, nil)
		var se *SyntaxError
		if !errors.As(err, &se) {
			t.Errorf("Eval(%q) error = %v, want a *SyntaxError", src, err)
		}
	}
}

func TestHiddenEvaluationErrors(t *testing.T) {
	env := Env{"x": 3, "zero": 0, "big": 1e308, "abs": 5}
	tests := []struct {
		src  string
		want error
	}{
		{"1/0", ErrDivZero},
		{"0/0", ErrDivZero},
		{"x/0", ErrDivZero},
		{"1/(2-2)", ErrDivZero},
		{"1/zero", ErrDivZero},
		{"1/-0", ErrDivZero},
		{"1/(0*-1)", ErrDivZero},
		{"5%0", ErrDivZero},
		{"5%zero", ErrDivZero},
		{"0%0", ErrDivZero},
		{"1/0 + y", ErrDivZero},
		{"y + 1/0", ErrUndefined},
		{"y", ErrUndefined},
		{"Pi", ErrUndefined},
		{"E", ErrUndefined},
		{"min", ErrUndefined},
		{"max + 1", ErrUndefined},
		{"nosuch(1)", ErrUndefined},
		{"pi(1)", ErrUndefined},
		{"x(1)", ErrUndefined},
		{"Abs(1)", ErrUndefined},
		{"nosuch(1/0)", ErrUndefined},
		{"nosuch(y)", ErrUndefined},
		{"nosuch()", ErrUndefined},
		{"abs()", ErrArity},
		{"abs(1, 2)", ErrArity},
		{"sqrt()", ErrArity},
		{"floor(1,2)", ErrArity},
		{"ceil()", ErrArity},
		{"min()", ErrArity},
		{"max()", ErrArity},
		{"abs(1, 2/0)", ErrDivZero},
		{"abs(y, 2/0)", ErrUndefined},
		{"min(1/0, y)", ErrDivZero},
		{"min(y, 1/0)", ErrUndefined},
		{"sqrt(1, -1)", ErrArity},
		{"sqrt(-1)", ErrDomain},
		{"sqrt(0-0.0001)", ErrDomain},
		{"1e999", ErrDomain},
		{"-1e999", ErrDomain},
		{"1 + 1e999", ErrDomain},
		{"big*10", ErrDomain},
		{"big+big", ErrDomain},
		{"-big-big", ErrDomain},
		{"2^2000", ErrDomain},
		{"0^-1", ErrDomain},
		{"0^(0-1)", ErrDomain},
		{"(-8)^(1/3)", ErrDomain},
		{"(-1)^0.5", ErrDomain},
		{"10^400", ErrDomain},
		{"big/1e-10", ErrDomain},
		{"min(big*10, 1)", ErrDomain},
		{"abs(big*big)", ErrDomain},
		{"1/0 * y", ErrDivZero},
		{"(1/0) + (2^2000)", ErrDivZero},
		{"(2^2000) + (1/0)", ErrDomain},
		{"(2^2000) + y", ErrDomain},
		{"1 + (3 % zero)", ErrDivZero},
	}
	for _, tt := range tests {
		got, err := Eval(tt.src, env)
		if !errors.Is(err, tt.want) {
			t.Errorf("Eval(%q) = %v, %v; want an error that wraps %v", tt.src, got, err, tt.want)
			continue
		}
		var se *SyntaxError
		if errors.As(err, &se) {
			t.Errorf("Eval(%q) returned a syntax error: %v", tt.src, err)
		}
		if got != 0 {
			t.Errorf("Eval(%q) returned %v with an error, want 0", tt.src, got)
		}
		for _, other := range []error{ErrDivZero, ErrUndefined, ErrArity, ErrDomain} {
			if other != tt.want && errors.Is(err, other) {
				t.Errorf("Eval(%q) error %v also matches %v", tt.src, err, other)
			}
		}
	}
}

func TestHiddenNilEnvAndReuse(t *testing.T) {
	if _, err := Eval("x", nil); !errors.Is(err, ErrUndefined) {
		t.Errorf("Eval(x, nil) error = %v, want ErrUndefined", err)
	}
	env := Env{"x": 2}
	for i := 0; i < 3; i++ {
		if got, err := Eval("x*x", env); err != nil || got != 4 {
			t.Fatalf("Eval(x*x) = %v, %v", got, err)
		}
	}
	if len(env) != 1 || env["x"] != 2 {
		t.Errorf("env changed: %v", env)
	}
}

func TestHiddenLongInput(t *testing.T) {
	src := "1"
	for i := 0; i < 2000; i++ {
		src += " + 1"
	}
	if got, err := Eval(src, nil); err != nil || got != 2001 {
		t.Errorf("sum = %v, %v, want 2001", got, err)
	}
	nested := ""
	for i := 0; i < 500; i++ {
		nested += "("
	}
	nested += "7"
	for i := 0; i < 500; i++ {
		nested += ")"
	}
	if got, err := Eval(nested, nil); err != nil || got != 7 {
		t.Errorf("nested = %v, %v, want 7", got, err)
	}
	if _, err := Eval(nested[:len(nested)-1], nil); err == nil {
		t.Error("an unclosed parenthesis was accepted")
	} else {
		var se *SyntaxError
		if !errors.As(err, &se) || se.Pos != len(nested)-1 {
			t.Errorf("unclosed: error %v, want a syntax error at %d", err, len(nested)-1)
		}
	}
}
EOF

go test -race ./...
