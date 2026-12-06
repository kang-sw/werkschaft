package wsdashboard

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

const clipV2MaxExprNodes = 64

type clipV2ValueType string

const (
	clipV2Scalar clipV2ValueType = "Scalar"
	clipV2Vec3   clipV2ValueType = "Vec3"
	clipV2Point  clipV2ValueType = "Point"
)

// Fold only literal subtrees. Anchors, signals and clocks depend on the host.
type clipV2Value struct {
	kind    clipV2ValueType
	folded  bool
	numbers [3]float64
}

type clipV2Expr struct {
	nodes    int
	waveform bool
	anchors  []string
}

func (c *clipV2Check) value(raw any, types ...clipV2ValueType) error {
	_, err := c.readValue(raw, types...)
	return err
}

func (c *clipV2Check) readValue(raw any, types ...clipV2ValueType) ([]string, error) {
	var expr clipV2Expr
	value, err := expr.read(raw)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(types, value.kind) {
		if len(types) == 1 {
			return nil, fmt.Errorf("expected %s, got %s", types[0], value.kind)
		}
		return nil, fmt.Errorf("expected %s or %s, got %s", types[0], types[1], value.kind)
	}
	c.hasWaveform = c.hasWaveform || expr.waveform
	return expr.anchors, nil
}

func (e *clipV2Expr) read(raw any) (clipV2Value, error) {
	e.nodes++
	if e.nodes > clipV2MaxExprNodes {
		return clipV2Value{}, fmt.Errorf("expression exceeds %d nodes", clipV2MaxExprNodes)
	}
	if number, ok := raw.(float64); ok {
		return clipV2Value{clipV2Scalar, true, [3]float64{number}}, nil
	}
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return clipV2Value{}, errors.New("expected a number or ValueExpr array")
	}
	op, isOp := list[0].(string)
	if !isOp {
		if len(list) != 3 {
			return clipV2Value{}, errors.New("a Vec3 literal requires three Scalar expressions")
		}
		return e.scalarOp("vec", list)
	}
	args := list[1:]
	var value clipV2Value
	var err error
	switch op {
	case "add", "sub", "mul", "lerp":
		value, err = e.arithmetic(op, args)
	case "x", "y", "z":
		value, err = e.axis(op, args)
	case "pos_of", "uv_of", "rel", "local", "clock", "sig":
		value, err = e.namedOp(op, args)
	default:
		value, err = e.scalarOp(op, args)
	}
	if err != nil {
		return clipV2Value{}, fmt.Errorf("%s: %w", op, err)
	}
	return value, nil
}

func (e *clipV2Expr) arithmetic(op string, args []any) (clipV2Value, error) {
	arity := 2
	if op == "lerp" {
		arity = 3
	}
	if len(args) != arity {
		return clipV2Value{}, errors.New("invalid expression arity")
	}
	a, err := e.read(args[0])
	if err != nil {
		return clipV2Value{}, err
	}
	b, err := e.read(args[1])
	if err != nil {
		return clipV2Value{}, err
	}

	out := clipV2Value{kind: clipV2ArithmeticType(op, a.kind, b.kind), folded: a.folded && b.folded}
	if out.kind == "" {
		return clipV2Value{}, fmt.Errorf("incompatible operand types %s and %s", a.kind, b.kind)
	}
	var u clipV2Value
	if op == "lerp" {
		u, err = e.scalar(args[2])
		if err != nil {
			return clipV2Value{}, err
		}
		out.folded = out.folded && u.folded
	}
	if !out.folded {
		return out, nil
	}

	components := 3
	if out.kind == clipV2Scalar {
		components = 1
	}
	for i := range components {
		x, y := a.numbers[i], b.numbers[i]
		switch op {
		case "add":
			out.numbers[i] = x + y
		case "sub":
			out.numbers[i] = x - y
		case "mul":
			if a.kind == clipV2Scalar {
				x = a.numbers[0]
			}
			if b.kind == clipV2Scalar {
				y = b.numbers[0]
			}
			out.numbers[i] = x * y
		case "lerp":
			out.numbers[i] = x + float64((y-x)*u.numbers[0])
		}
	}
	return clipV2FiniteFold(out)
}

func clipV2ArithmeticType(op string, a, b clipV2ValueType) clipV2ValueType {
	switch op {
	case "add":
		switch {
		case a == b && a != clipV2Point:
			return a
		case a == clipV2Point && b == clipV2Vec3, a == clipV2Vec3 && b == clipV2Point:
			return clipV2Point
		}
	case "sub":
		switch {
		case a == b && a == clipV2Point:
			return clipV2Vec3
		case a == b, a == clipV2Point && b == clipV2Vec3:
			return a
		}
	case "mul":
		switch {
		case a == clipV2Scalar && b != clipV2Point:
			return b
		case b == clipV2Scalar && a == clipV2Vec3:
			return a
		}
	case "lerp":
		if a == b {
			return a
		}
	}
	return ""
}

func (e *clipV2Expr) axis(op string, args []any) (clipV2Value, error) {
	if len(args) != 1 {
		return clipV2Value{}, errors.New("invalid expression arity")
	}
	value, err := e.read(args[0])
	if err != nil {
		return clipV2Value{}, err
	}
	if value.kind == clipV2Scalar {
		return clipV2Value{}, errors.New("expected Vec3 or Point")
	}
	return clipV2Value{clipV2Scalar, value.folded, [3]float64{value.numbers[op[0]-'x']}}, nil
}

type clipV2ExprArity struct{ min, max int }

var clipV2NamedArity = map[string]clipV2ExprArity{
	"pos_of": {1, 1},
	"uv_of":  {3, 4},
	"rel":    {4, 4},
	"local":  {4, 4},
	"clock":  {1, 3},
	"sig":    {1, 1},
}

func (e *clipV2Expr) namedOp(op string, args []any) (clipV2Value, error) {
	arity := clipV2NamedArity[op]
	if len(args) < arity.min || len(args) > arity.max {
		return clipV2Value{}, errors.New("invalid expression arity")
	}
	if !clipV2String(args[0]) {
		return clipV2Value{}, errors.New("expected a non-empty literal name")
	}
	for _, arg := range args[1:] {
		if _, err := e.scalar(arg); err != nil {
			return clipV2Value{}, err
		}
	}
	kind := clipV2Point
	switch op {
	case "local":
		kind = clipV2Vec3
	case "clock":
		if !clipV2OneOf(args[0], "typing", "breath", "idle") {
			return clipV2Value{}, errors.New("unknown clock")
		}
		kind = clipV2Scalar
		e.waveform = true
	case "sig":
		if !clipV2OneOf(args[0], "mood.energy", "speech.amp", "speech.env", "rail.vel", "rail.vel.smooth", "working.weight") {
			return clipV2Value{}, errors.New("unknown signal")
		}
		kind = clipV2Scalar
	}
	if clipV2OneOf(op, "pos_of", "uv_of", "rel", "local") {
		e.anchors = append(e.anchors, args[0].(string))
	}
	return clipV2Value{kind: kind}, nil
}

var clipV2ScalarArity = map[string]clipV2ExprArity{
	"vec":   {3, 3},
	"clamp": {3, 3},
	"abs":   {1, 1},
	"min":   {2, 2},
	"max":   {2, 2},
	"remap": {5, 5},
	"osc":   {2, 3},
	"pulse": {2, 4},
	"noise": {2, 3},
}

func (e *clipV2Expr) scalarOp(op string, args []any) (clipV2Value, error) {
	arity, ok := clipV2ScalarArity[op]
	if !ok {
		return clipV2Value{}, errors.New("unknown ValueExpr operator")
	}
	if len(args) < arity.min || len(args) > arity.max {
		return clipV2Value{}, errors.New("invalid expression arity")
	}
	var values [5]clipV2Value
	folded := true
	for i, arg := range args {
		value, err := e.scalar(arg)
		if err != nil {
			return clipV2Value{}, err
		}
		values[i] = value
		folded = folded && value.folded
	}
	switch op {
	case "osc", "pulse", "noise":
		if err := clipV2WaveformArgs(op, values[:len(args)]); err != nil {
			return clipV2Value{}, err
		}
		e.waveform = true
		return clipV2Value{kind: clipV2Scalar}, nil
	case "vec":
		return clipV2Value{clipV2Vec3, folded, [3]float64{values[0].numbers[0], values[1].numbers[0], values[2].numbers[0]}}, nil
	default:
		if !folded {
			return clipV2Value{kind: clipV2Scalar}, nil
		}
		var numbers [5]float64
		for i, value := range values {
			numbers[i] = value.numbers[0]
		}
		out := clipV2Value{clipV2Scalar, true, [3]float64{clipV2FoldScalar(op, numbers)}}
		return clipV2FiniteFold(out)
	}
}

func (e *clipV2Expr) scalar(raw any) (clipV2Value, error) {
	value, err := e.read(raw)
	if err != nil {
		return clipV2Value{}, err
	}
	if value.kind != clipV2Scalar {
		return clipV2Value{}, fmt.Errorf("expected Scalar, got %s", value.kind)
	}
	return value, nil
}

func clipV2WaveformArgs(op string, args []clipV2Value) error {
	phaseIndex := 2
	switch op {
	case "noise":
		return nil
	case "pulse":
		if len(args) > 2 && args[2].folded && (args[2].numbers[0] <= 0 || args[2].numbers[0] >= 1) {
			return errors.New("duty must be between 0 and 1, exclusive")
		}
		phaseIndex = 3
	}
	if len(args) > phaseIndex && args[phaseIndex].folded {
		phase := args[phaseIndex].numbers[0]
		if phase < 0 || phase > 1 {
			return errors.New("phase must be between 0 and 1 cycles")
		}
	}
	return nil
}

func clipV2FoldScalar(op string, n [5]float64) float64 {
	switch op {
	case "clamp":
		return math.Min(math.Max(n[0], n[1]), n[2])
	case "abs":
		return math.Abs(n[0])
	case "min":
		return math.Min(n[0], n[1])
	case "max":
		return math.Max(n[0], n[1])
	case "remap":
		u := (n[0] - n[1]) / (n[2] - n[1])
		u = math.Min(math.Max(u, 0), 1)
		return n[3] + float64((n[4]-n[3])*u)
	}
	panic("unsupported scalar fold: " + op)
}

func clipV2FiniteFold(value clipV2Value) (clipV2Value, error) {
	for _, component := range value.numbers {
		if !companionFinite(component) {
			return clipV2Value{}, errors.New("non-finite constant expression")
		}
	}
	return value, nil
}
