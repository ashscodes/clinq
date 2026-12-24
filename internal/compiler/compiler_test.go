package compiler

import (
	"errors"
	"maps"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/eval"
	"github.com/ashscodes/clinq/internal/lexer"
	"github.com/ashscodes/clinq/internal/parser"
	"github.com/ashscodes/clinq/internal/token"
)

func BenchmarkCompileExpression(b *testing.B) {
	tokens, err := lexer.Lex("age >= 18")
	if err != nil {
		b.Fatal(err)
	}

	cursor, err := parser.NewCursor(tokens)
	if err != nil {
		b.Fatal(err)
	}

	tree, err := parser.ParseExpression(cursor)
	if err != nil {
		b.Fatal(err)
	}

	_, err = cursor.Expect(token.EOF, "expected end of expression")
	if err != nil {
		b.Fatal(err)
	}

	_, err = CompileExpression(tree)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	// Reuse the parsed tree so the timing covers compilation alone.
	for b.Loop() {
		CompileExpression(tree)
	}
}

func BenchmarkEvaluateBuiltin(b *testing.B) {
	cases := []struct {
		name   string
		source string
		want   any
	}{
		{
			"Field",
			"name",
			"BLUEBIRD",
		},
		{
			"Length",
			"len(name)",
			int64(8),
		},
		{
			"Contains",
			`contains(name, "BLUE")`,
			true,
		},
		{
			"Lower",
			"lower(name)",
			"bluebird",
		},
		{
			"Nested",
			`contains(lower(name), "blue")`,
			true,
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			run, err := compileSource(tc.source)
			if err != nil {
				b.Fatal(err)
			}

			item := core.Item{
				"name": "BLUEBIRD",
			}

			got, err := run(item)
			if err != nil || got != tc.want {
				b.Fatalf("got %v (%T), %v; want %v (%T)", got, got, err, tc.want, tc.want)
			}

			b.ReportAllocs()
			for b.Loop() {
				run(item)
			}
		})
	}
}

func BenchmarkEvaluateExpression(b *testing.B) {
	cases := []struct {
		name   string
		source string
		price  any
	}{
		{
			"IntInt",
			"price > 100",
			int64(125),
		},
		{
			"FloatFloat",
			"price > 100.0",
			float64(125.5),
		},
		{
			"IntFloat",
			"price > 100.0",
			int64(125),
		},
		{
			"FloatInt",
			"price > 100",
			float64(125.5),
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			run, err := compileSource(tc.source)
			if err != nil {
				b.Fatal(err)
			}

			item := core.Item{"price": tc.price}
			got, err := run(item)
			if err != nil || got != true {
				b.Fatalf("got %v, %v; want true", got, err)
			}

			b.ReportAllocs()
			// Compile once outside the loop to measure the cost of checking
			// one record each time.
			for b.Loop() {
				run(item)
			}
		})
	}
}

func BenchmarkEvaluateShortCircuit(b *testing.B) {
	run, err := compileSource("active && age >= 18")
	if err != nil {
		b.Fatal(err)
	}

	cases := []struct {
		name string
		item core.Item
		want bool
	}{
		{
			"Skipped",
			core.Item{
				"active": false,
				"age":    int64(26),
			},
			false,
		},
		{
			"Evaluated",
			core.Item{
				"active": true,
				"age":    int64(26),
			},
			true,
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			got, err := run(tc.item)
			if err != nil || got != tc.want {
				b.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}

			b.ReportAllocs()
			for b.Loop() {
				run(tc.item)
			}
		})
	}
}

func FuzzCompile(f *testing.F) {
	seeds := []string{
		"",
		"age + 5 > 30 && active",
		`contains(lower(name), "blue")`,
		"false && missing",
		"1 / 0",
		"-9223372036854775808",
		"9223372036854775808",
		"1e999",
		"len(",
	}

	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, source string) {
		firstRun, firstErr := compileSource(source)
		secondRun, secondErr := compileSource(source)

		if (firstErr == nil) != (secondErr == nil) {
			t.Fatalf("inconsistent compilation errors: %v and %v", firstErr, secondErr)
		}

		if firstErr != nil {
			if firstRun != nil || secondRun != nil {
				t.Fatal("compilation returned a partial evaluator")
			}

			if reflect.TypeOf(firstErr) != reflect.TypeOf(secondErr) ||
				firstErr.Error() != secondErr.Error() {
				t.Fatalf("inconsistent compilation errors: %v and %v", firstErr, secondErr)
			}

			compileErr, ok := errors.AsType[*Error](firstErr)
			if ok {
				start := compileErr.Span.Start.Offset
				end := compileErr.Span.End.Offset
				if start < 0 || end <= start || end > len(source) {
					t.Fatalf("invalid compile error span %+v", compileErr.Span)
				}
			}

			firstSpan, firstHasSpan := fuzzErrorSpan(firstErr)
			secondSpan, secondHasSpan := fuzzErrorSpan(secondErr)
			if firstHasSpan != secondHasSpan || (firstHasSpan && firstSpan != secondSpan) {
				t.Fatalf("inconsistent compilation spans: %+v and %+v", firstSpan, secondSpan)
			}
			return
		}

		if firstRun == nil || secondRun == nil {
			t.Fatal("successful compilation returned a nil evaluator")
		}

		item := core.Item{
			"age":    int64(26),
			"active": true,
			"name":   "BLUE",
			"nested": map[string]any{
				"value": int64(3),
			},
			"items": []any{int64(1)},
		}

		// Run the first function twice to catch changes between calls. A
		// separately compiled function should give the same result on the
		// same record.
		first, firstEvalErr := firstRun(item)
		second, secondEvalErr := firstRun(item)
		third, thirdEvalErr := secondRun(item)

		if firstEvalErr != nil && first != nil {
			t.Fatal("evaluation returned a result with an error")
		}

		for _, result := range []struct {
			value any
			err   error
		}{
			{second, secondEvalErr},
			{third, thirdEvalErr},
		} {
			if result.err != nil && result.value != nil {
				t.Fatal("evaluation returned a result with an error")
			}

			if (firstEvalErr == nil) != (result.err == nil) {
				t.Fatalf("inconsistent evaluation errors: %v and %v", firstEvalErr, result.err)
			}

			if firstEvalErr != nil {
				if reflect.TypeOf(firstEvalErr) != reflect.TypeOf(result.err) ||
					firstEvalErr.Error() != result.err.Error() {
					t.Fatalf("inconsistent evaluation errors: %v and %v", firstEvalErr, result.err)
				}

				firstSpan, firstHasSpan := fuzzErrorSpan(firstEvalErr)
				otherSpan, otherHasSpan := fuzzErrorSpan(result.err)
				if firstHasSpan != otherHasSpan || (firstHasSpan && firstSpan != otherSpan) {
					t.Fatalf("inconsistent evaluation spans: %+v and %+v", firstSpan, otherSpan)
				}
			} else if !reflect.DeepEqual(first, result.value) {
				t.Fatalf("inconsistent values: %#v and %#v", first, result.value)
			}
		}

		if firstEvalErr != nil {
			evalErr, ok := errors.AsType[*eval.Error](firstEvalErr)
			if !ok {
				t.Fatalf("got error %v, want *eval.Error", firstEvalErr)
			}

			start := evalErr.Span.Start.Offset
			end := evalErr.Span.End.Offset
			if start < 0 || end <= start || end > len(source) {
				t.Fatalf("invalid evaluation error span %+v", evalErr.Span)
			}
		}
	})
}

func TestBinaryErrorSpan(t *testing.T) {
	tests := []struct {
		source  string
		item    core.Item
		want    token.Span
		wantErr string
	}{
		{
			"age + 5 > 30 && active",
			core.Item{
				"age": int64(math.MaxInt64)},
			token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 5,
					Line:   1,
					Column: 6,
				},
			},
			"overflow",
		},
		{
			"1 / 0",
			core.Item{},
			token.Span{
				Start: token.Position{
					Offset: 2,
					Line:   1,
					Column: 3,
				},
				End: token.Position{
					Offset: 3,
					Line:   1,
					Column: 4,
				},
			},
			"division by zero",
		},
		{
			"age + 1",
			core.Item{},
			token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 3,
					Line:   1,
					Column: 4,
				},
			},
			`field "age" not found`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			_, err = run(tc.item)
			evalErr, ok := errors.AsType[*eval.Error](err)
			if !ok {
				t.Fatalf("got error %v, want *eval.Error", err)
			}
			if evalErr.Span != tc.want {
				t.Errorf("got span %+v, want %+v", evalErr.Span, tc.want)
			}
			if !strings.Contains(evalErr.Error(), tc.wantErr) {
				t.Errorf("got error %v, want %q", evalErr, tc.wantErr)
			}
		})
	}
}

func TestCallCompileErrorSpan(t *testing.T) {
	tests := []struct {
		source  string
		want    token.Span
		wantErr string
	}{
		{
			"unknown()",
			token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 7,
					Line:   1,
					Column: 8,
				},
			},
			"unknown function",
		},
		{
			"1 + len()",
			token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 7,
					Line:   1,
					Column: 8,
				},
			},
			"expects 1 argument",
		},
		{
			"len(lower())",
			token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 9,
					Line:   1,
					Column: 10,
				},
			},
			"expects 1 argument",
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			_, err := compileSource(tc.source)
			compileErr, ok := errors.AsType[*Error](err)
			if !ok {
				t.Fatalf("got error %v, want *Error", err)
			}

			if compileErr.Span != tc.want {
				t.Errorf("got span %+v, want %+v", compileErr.Span, tc.want)
			}

			if !strings.Contains(compileErr.Error(), tc.wantErr) {
				t.Errorf("got error %v, want %q", compileErr, tc.wantErr)
			}

			if errors.Unwrap(compileErr) == nil {
				t.Error("expected an underlying error")
			}
		})
	}
}

func TestCallErrorSpan(t *testing.T) {
	tests := []struct {
		source  string
		want    token.Span
		wantErr string
	}{
		{
			"len(null)",
			token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 3,
					Line:   1,
					Column: 4,
				},
			},
			"len requires a string",
		},
		{
			"len(lower(null))",
			token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 9,
					Line:   1,
					Column: 10,
				},
			},
			"lower requires a string",
		},
		{
			"len(missing)",
			token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 11,
					Line:   1,
					Column: 12,
				},
			},
			`field "missing" not found`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			_, err = run(core.Item{})
			evalErr, ok := errors.AsType[*eval.Error](err)
			if !ok {
				t.Fatalf("got error %v, want *eval.Error", err)
			}

			if evalErr.Span != tc.want {
				t.Errorf("got span %+v, want %+v", evalErr.Span, tc.want)
			}

			if !strings.Contains(evalErr.Error(), tc.wantErr) {
				t.Errorf("got error %v, want %q", evalErr, tc.wantErr)
			}
		})
	}
}

func TestCallEvaluatesArgumentsBeforeCheckingTypes(t *testing.T) {
	// The lookup for "missing" fails before contains gets a chance
	// to reject the number passed as its first argument.
	run, err := compileSource("contains(1, missing)")
	if err != nil {
		t.Fatal(err)
	}

	got, err := run(core.Item{})
	if got != nil {
		t.Errorf("got %v, want nil", got)
	}

	evalErr, ok := errors.AsType[*eval.Error](err)
	if !ok {
		t.Fatalf("got error %v, want *eval.Error", err)
	}

	want := token.Span{
		Start: token.Position{
			Offset: 12,
			Line:   1,
			Column: 13,
		},
		End: token.Position{
			Offset: 19,
			Line:   1,
			Column: 20,
		},
	}

	if evalErr.Span != want {
		t.Errorf("got span %+v, want %+v", evalErr.Span, want)
	}

	if !strings.Contains(err.Error(), `field "missing" not found`) {
		t.Errorf("got error %v, want missing field", err)
	}
}

func TestCompileAddition(t *testing.T) {
	run, err := compileSource("age + 5")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		age  int64
		want int64
	}{
		{20, 25},
		{37, 42},
	} {
		got, err := run(core.Item{"age": tc.age})
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("age %d: got %v (%T), want int64(%d)",
				tc.age, got, got, tc.want)
		}
	}
}

func TestCompileAdditionErrors(t *testing.T) {
	tests := []struct {
		name    string
		item    core.Item
		wantErr string
	}{
		{
			"left field",
			core.Item{},
			`field "left" not found`,
		},
		{
			"right field",
			core.Item{
				"left": int64(1),
			},
			`field "right" not found`,
		},
		{
			"operand type",
			core.Item{
				"left":  true,
				"right": int64(1),
			},
			"cannot add",
		},
		{
			"overflow",
			core.Item{
				"left":  int64(math.MaxInt64),
				"right": int64(1),
			},
			"overflow",
		},
	}

	run, err := compileSource("left + right")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := run(tc.item)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("got error %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestCompileCallArgumentOrder(t *testing.T) {
	// Both fields are missing from the first record. Supplying just the
	// first field moves the error to the second, showing that arguments are
	// read from left to right.
	run, err := compileSource("contains(first, second)")
	if err != nil {
		t.Fatal(err)
	}

	_, err = run(core.Item{})
	if err == nil || !strings.Contains(err.Error(), `field "first" not found`) {
		t.Errorf("got error %v, want missing first field", err)
	}

	_, err = run(core.Item{"first": "text"})
	if err == nil || !strings.Contains(err.Error(), `field "second" not found`) {
		t.Errorf("got error %v, want missing second field", err)
	}
}

func TestCompileCallErrors(t *testing.T) {
	tests := []struct {
		source  string
		wantErr string
	}{
		{
			"len()",
			"expects 1 argument",
		},
		{
			"len(1, 2)",
			"expects 1 argument",
		},
		{
			"unknown()",
			"unknown function",
		},
		{
			`Len("x")`,
			"unknown function",
		},
		{
			"false && unknown()",
			"unknown function",
		},
		{
			"true || len()",
			"expects 1 argument",
		},
		{
			"false && lower()",
			"expects 1 argument",
		},
		{
			"contains(1)",
			"expects 2 arguments",
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			_, err := compileSource(tc.source)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("got error %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestCompileContainsCall(t *testing.T) {
	run, err := compileSource(`contains(lower(name), "blue")`)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		want bool
	}{
		{"BLUEBIRD", true},
		{"red", false},
	} {
		got, err := run(core.Item{"name": tc.name})
		if err != nil {
			t.Fatal(err)
		}

		if got != tc.want {
			t.Errorf("name %q: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCompileDivision(t *testing.T) {
	tests := []struct {
		source  string
		want    any
		wantErr bool
	}{
		{
			"5 / 2",
			float64(2.5),
			false,
		},
		{
			"4 / 2",
			float64(2),
			false,
		},
		{
			"1 / 0",
			nil,
			true,
		},
		{
			"1 / -0.0",
			nil,
			true,
		},
		{
			"9007199254740993 / 1",
			nil,
			true,
		},
		{
			"1e308 / 1e-308",
			nil,
			true,
		},
		{
			"false && (1 / 0 > 0)",
			false,
			false,
		},
		{
			"false || (1 / 0 > 0)",
			nil,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}

func TestCompileDoesNotReturnPartialEvaluator(t *testing.T) {
	for _, source := range []string{
		"age + 9223372036854775808",
		"len(1e999)",
		"false && unknown()",
	} {
		t.Run(source, func(t *testing.T) {
			run, err := compileSource(source)
			if err == nil {
				t.Fatal("expected an error")
			}

			if run != nil {
				t.Fatal("expected no evaluator")
			}
		})
	}
}

func TestCompileEquality(t *testing.T) {
	tests := []struct {
		source  string
		want    bool
		wantErr bool
	}{
		{
			"1 == 1.0",
			true,
			false,
		},
		{
			"0 == -0.0",
			true,
			false,
		},
		{
			"9007199254740993 == 9007199254740992.0",
			false,
			false,
		},
		{
			"null == null",
			true,
			false,
		},
		{
			"null != 0",
			true,
			false,
		},
		{
			`1 == "1"`,
			false,
			false,
		},
		{
			`1 != "1"`,
			true,
			false,
		},
		{
			`"a" == "a"`,
			true,
			false,
		},
		{
			"true != false",
			true,
			false,
		},
		{
			"object == null",
			false,
			true,
		},
		{
			"null != object",
			false,
			true,
		},
		{
			"array != null",
			false,
			true,
		},
		{
			"null == array",
			false,
			true,
		},
		{
			"0.1 + 0.2 == 0.3",
			false,
			false,
		},
	}

	item := core.Item{
		"object": map[string]any{},
		"array":  []any{},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(item)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v", got, got, tc.want)
			}
		})
	}
}

func TestCompileExpressionAcrossRecords(t *testing.T) {
	run, err := compileSource("age + 5 > 30 && active")
	if err != nil {
		t.Fatal(err)
	}

	first := core.Item{
		"active": true,
		"age":    int64(26),
	}

	tests := []struct {
		name    string
		item    core.Item
		want    bool
		wantErr string
	}{
		{
			"both true",
			first,
			true,
			"",
		},
		{
			"short circuit",
			core.Item{
				"age": int64(25),
			},
			false,
			"",
		},
		{
			"missing active",
			core.Item{
				"age": int64(26),
			},
			false,
			`field "active" not found`,
		},
		{
			"repeat after error",
			first,
			true,
			"",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := maps.Clone(tc.item)
			got, err := run(tc.item)

			if !maps.Equal(tc.item, before) {
				t.Errorf("record changed: got %v, want %v", tc.item, before)
			}

			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("got error %v, want %q", err, tc.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v", got, got, tc.want)
			}
		})
	}
}

func TestCompileField(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		item    core.Item
		want    any
		wantErr bool
	}{
		{
			"field",
			"age",
			core.Item{
				"age": int64(20),
			},
			int64(20),
			false,
		},
		{
			"null",
			"age",
			core.Item{"age": nil},
			nil,
			false,
		},
		{
			"missing",
			"age",
			core.Item{},
			nil,
			true,
		},
		{
			"nested",
			"address.city",
			core.Item{
				"address": map[string]any{
					"city": "Paris",
				},
			},
			"Paris",
			false,
		},
		{
			"non-object",
			"address.city",
			core.Item{"address": int64(42)},
			nil,
			true,
		},
		{
			"nil record",
			"age",
			nil,
			nil,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(tc.item)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}

func TestCompileFloatAddition(t *testing.T) {
	tests := []struct {
		source  string
		want    float64
		wantErr bool
	}{
		{
			"2 + 0.5",
			2.5,
			false,
		},
		{
			"9007199254740994 + 0.0",
			9007199254740994,
			false,
		},
		{
			"9007199254740993 + 0.5",
			0,
			true,
		},
		{
			"1e308 + 1e308",
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want float64(%v)", got, got, tc.want)
			}
		})
	}
}

func TestCompileFloatLiteral(t *testing.T) {
	tests := []struct {
		source string
		want   float64
	}{
		{"5.0", 5},
		{"1.25", 1.25},
		{"1E+2", 100},
		{"1e-9999", 0},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want float64(%v)", got, got, tc.want)
			}
		})
	}
}

func TestCompileFloatLiteralOutOfRange(t *testing.T) {
	_, err := compileSource("1e999")
	if err == nil {
		t.Fatal("expected an out-of-range error")
	}
}

func TestCompileGreater(t *testing.T) {
	tests := []struct {
		source  string
		want    bool
		wantErr bool
	}{
		{
			"31 > 30",
			true,
			false,
		},
		{
			"30 > 30",
			false,
			false,
		},
		{
			"9007199254740993 > 9007199254740992.0",
			true,
			false,
		},
		{
			"9223372036854775807 > 9223372036854775808.0",
			false,
			false,
		},
		{
			`"b" > "a"`,
			true,
			false,
		},
		{
			`"a" > "b"`,
			false,
			false,
		},
		{
			`1 > "1"`,
			false,
			true,
		},
		{
			"true > false",
			false,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v", got, got, tc.want)
			}
		})
	}
}

func TestCompileGroup(t *testing.T) {
	run, err := compileSource("(age + 5) + 2")
	if err != nil {
		t.Fatal(err)
	}

	got, err := run(core.Item{"age": int64(20)})
	if err != nil {
		t.Fatal(err)
	}

	if got != int64(27) {
		t.Errorf("got %v (%T), want int64(27)", got, got)
	}
}

func TestCompileGroupPreservesChildError(t *testing.T) {
	run, err := compileSource("(age)")
	if err != nil {
		t.Fatal(err)
	}

	_, err = run(core.Item{})
	if err == nil || !strings.Contains(err.Error(), `field "age" not found`) {
		t.Errorf("got error %v, want missing age field", err)
	}
}

func TestCompileIntegerLiteral(t *testing.T) {
	run, err := compileSource("5")
	if err != nil {
		t.Fatal(err)
	}

	got, err := run(core.Item{})
	if err != nil {
		t.Fatal(err)
	}

	if got != int64(5) {
		t.Errorf("got %v (%T), want int64(5)", got, got)
	}
}

func TestCompileIntegerLiteralOutOfRange(t *testing.T) {
	_, err := compileSource("9223372036854775808")
	if err == nil {
		t.Fatal("expected an out-of-range error")
	}
}

func TestCompileLengthCall(t *testing.T) {
	run, err := compileSource("len(name)")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		item    core.Item
		want    int64
		wantErr string
	}{
		{
			"ASCII",
			core.Item{
				"name": "Bob",
			},
			3,
			"",
		},
		{
			"Unicode",
			core.Item{
				"name": "caf\u00e9",
			},
			4,
			"",
		},
		{
			"combining mark",
			core.Item{
				"name": "e\u0301",
			},
			2,
			"",
		},
		{
			"wrong type",
			core.Item{
				"name": nil,
			},
			0,
			"len requires a string",
		},
		{
			"missing",
			core.Item{},
			0,
			`field "name" not found`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := run(tc.item)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("got error %v, want %q", err, tc.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want int64(%d)", got, got, tc.want)
			}
		})
	}
}

func TestCompileLogical(t *testing.T) {
	tests := []struct {
		source  string
		want    bool
		wantErr string
	}{
		{
			"false && missing",
			false,
			"",
		},
		{
			"true || missing",
			true,
			"",
		},
		{
			"true && false",
			false,
			"",
		},
		{
			"false || true",
			true,
			"",
		},
		{
			"true && missing",
			false,
			`field "missing" not found`,
		},
		{
			"false || missing",
			false,
			`field "missing" not found`,
		},
		{
			"1 && missing",
			false,
			"left operand must be boolean",
		},
		{
			"true && 1",
			false,
			"right operand must be boolean",
		},
		{
			"false || 1",
			false,
			"right operand must be boolean",
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("got error %v, want %q", err, tc.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v", got, got, tc.want)
			}
		})
	}
}

func TestCompileLogicalChecksSkippedBranch(t *testing.T) {
	// The right side would be skipped when running the query. The compiler
	// still has to reject the integer that exceeds the int64 range.
	_, err := compileSource("false && (9223372036854775808 + 1)")
	if err == nil {
		t.Fatal("expected a compile error in the right operand")
	}
}

func TestCompileMultiplication(t *testing.T) {
	tests := []struct {
		source  string
		want    any
		wantErr bool
	}{
		{
			"2 + 3 * 4",
			int64(14),
			false,
		},
		{
			"(2 + 3) * 4",
			int64(20),
			false,
		},
		{
			"3 * 0.5",
			1.5,
			false,
		},
		{
			"4611686018427387904 * 2",
			nil,
			true,
		},
		{
			"9007199254740993 * 1.0",
			nil,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}

func TestCompileNegation(t *testing.T) {
	tests := []struct {
		source string
		item   core.Item
		want   any
	}{
		{
			"-5",
			core.Item{},
			int64(-5),
		},
		{
			"-1.5",
			core.Item{},
			float64(-1.5),
		},
		{
			"-age",
			core.Item{"age": int64(20)},
			int64(-20),
		},
		{
			"-(5 + 2)",
			core.Item{},
			int64(-7),
		},
		{
			"-9223372036854775808",
			core.Item{},
			int64(math.MinInt64),
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(tc.item)
			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}

func TestCompileNegationOutOfRange(t *testing.T) {
	for _, source := range []string{
		"-9223372036854775809",
		"-(9223372036854775808)",
	} {
		t.Run(source, func(t *testing.T) {
			_, err := compileSource(source)
			if err == nil {
				t.Fatal("expected a compile error")
			}
		})
	}
}

func TestCompileNestedCall(t *testing.T) {
	run, err := compileSource("len(lower(name))")
	if err != nil {
		t.Fatal(err)
	}

	got, err := run(core.Item{"name": "\u00c9COLE"})
	if err != nil {
		t.Fatal(err)
	}

	if got != int64(5) {
		t.Errorf("got %v (%T), want int64(5)", got, got)
	}
}

func TestCompileNot(t *testing.T) {
	run, err := compileSource("!active")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		item    core.Item
		want    bool
		wantErr string
	}{
		{
			"true",
			core.Item{
				"active": true,
			},
			false,
			"",
		},
		{
			"false",
			core.Item{
				"active": false,
			},
			true,
			"",
		},
		{
			"wrong type",
			core.Item{
				"active": int64(1),
			},
			false,
			"cannot apply !",
		},
		{
			"null",
			core.Item{
				"active": nil,
			},
			false,
			"cannot apply !",
		},
		{
			"missing",
			core.Item{},
			false,
			`field "active" not found`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := run(tc.item)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("got error %v, want %q", err, tc.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v", got, got, tc.want)
			}
		})
	}
}

func TestCompileOrdering(t *testing.T) {
	tests := []struct {
		source  string
		want    bool
		wantErr bool
	}{
		{
			"1 < 2",
			true,
			false,
		},
		{
			"1 < 1",
			false,
			false,
		},
		{
			"1 <= 1.0",
			true,
			false,
		},
		{
			"2 <= 1",
			false,
			false,
		},
		{
			"2 >= 1",
			true,
			false,
		},
		{
			"1 >= 2",
			false,
			false,
		},
		{
			"9223372036854775807 < 9223372036854775808.0",
			true,
			false,
		},
		{
			`"a" <= "a"`,
			true,
			false,
		},
		{
			`"b" >= "a"`,
			true,
			false,
		},
		{
			"true <= false",
			false,
			true,
		},
		{
			`1 >= "1"`,
			false,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v", got, got, tc.want)
			}
		})
	}
}

func TestCompileRejectsNilExpression(t *testing.T) {
	run, err := CompileExpression(nil)
	if err == nil {
		t.Fatal("expected an error")
	}

	if run != nil {
		t.Fatal("expected no evaluator")
	}
}

func TestCompileRemainder(t *testing.T) {
	tests := []struct {
		source  string
		want    any
		wantErr bool
	}{
		{
			"5 % 2",
			int64(1),
			false,
		},
		{
			"-5 % 2",
			int64(-1),
			false,
		},
		{
			"5 % -2",
			int64(1),
			false,
		},
		{
			"-9223372036854775808 % -1",
			int64(0),
			false,
		},
		{
			"1 % 0",
			nil,
			true,
		},
		{
			"1.0 % 2",
			nil,
			true,
		},
		{
			"false && (1 % 0 > 0)",
			false,
			false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}

func TestCompileScalarLiterals(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   any
	}{
		{
			"true",
			"true",
			true,
		},
		{
			"false",
			"false",
			false,
		},
		{
			"null",
			"null",
			nil,
		},
		{
			"string",
			`"hello"`,
			"hello",
		},
		{
			"escaped slash",
			`"a\/b"`,
			"a/b",
		},
		{
			"surrogate pair",
			`"\uD83D\uDE00"`,
			"\U0001F600",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{})
			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}

func TestCompileSubtraction(t *testing.T) {
	tests := []struct {
		source  string
		want    any
		wantErr bool
	}{
		{
			"age - 5",
			int64(15),
			false,
		},
		{
			"1.5 - 2",
			-0.5,
			false,
		},
		{
			"-9223372036854775808 - 1",
			nil,
			true,
		},
		{
			"9007199254740993 - 0.5",
			nil,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := run(core.Item{"age": int64(20)})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}

func TestCompiledCallsConcurrent(t *testing.T) {
	run, err := compileSource(`contains(lower(name), "blue")`)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		item    core.Item
		want    bool
		wantErr string
	}{
		{
			"match",
			core.Item{
				"name": "BLUEBIRD",
			},
			true,
			"",
		},
		{
			"no match",
			core.Item{
				"name": "RED",
			},
			false,
			"",
		},
		{
			"empty",
			core.Item{
				"name": "",
			},
			false,
			"",
		},
		{
			"missing",
			core.Item{},
			false,
			`field "name" not found`,
		},
		{
			"wrong type",
			core.Item{
				"name": nil,
			},
			false,
			"lower requires a string",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for range 100 {
				got, err := run(tc.item)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("got error %v, want %q", err, tc.wantErr)
					}
					continue
				}

				if err != nil {
					t.Fatal(err)
				}

				if got != tc.want {
					t.Fatalf("got %v (%T), want %v", got, got, tc.want)
				}
			}
		})
	}
}

func TestCompiledFieldIsIndependent(t *testing.T) {
	tokens, err := lexer.Lex("address.city")
	if err != nil {
		t.Fatal(err)
	}

	cursor, err := parser.NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	expr, err := parser.ParseExpression(cursor)
	if err != nil {
		t.Fatal(err)
	}

	_, err = cursor.Expect(token.EOF, "expected end of expression")
	if err != nil {
		t.Fatal(err)
	}

	field, ok := expr.(*ast.Field)
	if !ok {
		t.Fatalf("got %T, want *ast.Field", expr)
	}

	wantSpan := field.Range
	run, err := CompileExpression(expr)
	if err != nil {
		t.Fatal(err)
	}

	// Change the original tree after compilation. The function should still
	// find Paris and report any lookup error at the original location.
	field.Parts[0] = "other"
	field.Range = token.Span{}

	item := core.Item{
		"address": map[string]any{
			"city": "Paris",
		},
		"other": map[string]any{
			"city": "London",
		},
	}

	got, err := run(item)
	if err != nil {
		t.Fatal(err)
	}

	if got != "Paris" {
		t.Errorf("got %v, want Paris", got)
	}

	_, err = run(core.Item{})
	evalErr, ok := errors.AsType[*eval.Error](err)
	if !ok {
		t.Fatalf("got error %v, want *eval.Error", err)
	}

	if evalErr.Span != wantSpan {
		t.Errorf("got span %+v, want %+v", evalErr.Span, wantSpan)
	}
}

func TestCompiledOperatorSpanIsIndependent(t *testing.T) {
	for _, source := range []string{"1 / 0", "!1"} {
		t.Run(source, func(t *testing.T) {
			tokens, err := lexer.Lex(source)
			if err != nil {
				t.Fatal(err)
			}

			cursor, err := parser.NewCursor(tokens)
			if err != nil {
				t.Fatal(err)
			}

			expr, err := parser.ParseExpression(cursor)
			if err != nil {
				t.Fatal(err)
			}

			_, err = cursor.Expect(token.EOF, "expected end of expression")
			if err != nil {
				t.Fatal(err)
			}

			var operator *token.Token
			switch node := expr.(type) {
			case *ast.Binary:
				operator = &node.Operator

			case *ast.Unary:
				operator = &node.Operator

			default:
				t.Fatalf("unexpected expression type %T", expr)
			}

			want := operator.Span
			run, err := CompileExpression(expr)
			if err != nil {
				t.Fatal(err)
			}

			// Clear the position in the tree to check that the compiled
			// function kept its own copy for reporting errors.
			operator.Span = token.Span{}

			_, err = run(core.Item{})
			evalErr, ok := errors.AsType[*eval.Error](err)
			if !ok {
				t.Fatalf("got error %v, want *eval.Error", err)
			}

			if evalErr.Span != want {
				t.Errorf("got span %+v, want %+v", evalErr.Span, want)
			}
		})
	}
}

func TestFieldErrorSpan(t *testing.T) {
	tests := []struct {
		source string
		item   core.Item
		want   token.Span
	}{
		{
			"age + 5 > 30 && active",
			core.Item{
				"age": int64(26),
			},
			token.Span{
				Start: token.Position{
					Offset: 16,
					Line:   1,
					Column: 17,
				},
				End: token.Position{
					Offset: 22,
					Line:   1,
					Column: 23,
				},
			},
		},
		{
			"len(address.city)",
			core.Item{
				"address": map[string]any{},
			},
			token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 16,
					Line:   1,
					Column: 17,
				},
			},
		},
		{
			"address.city",
			core.Item{
				"address": nil,
			},
			token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 12,
					Line:   1,
					Column: 13,
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			_, err = run(tc.item)
			evalErr, ok := errors.AsType[*eval.Error](err)
			if !ok {
				t.Fatalf("got error %v, want *eval.Error", err)
			}

			if evalErr.Span != tc.want {
				t.Errorf("got span %+v, want %+v", evalErr.Span, tc.want)
			}

			if errors.Unwrap(evalErr) == nil {
				t.Error("expected an underlying error")
			}
		})
	}
}

func TestLiteralCompileErrorSpan(t *testing.T) {
	tests := []struct {
		source string
		want   token.Span
	}{
		{
			"1 + 9223372036854775808",
			token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 23,
					Line:   1,
					Column: 24,
				},
			},
		},
		{
			"-9223372036854775809",
			token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 20,
					Line:   1,
					Column: 21,
				},
			},
		},
		{
			"-(9223372036854775808)",
			token.Span{
				Start: token.Position{
					Offset: 2,
					Line:   1,
					Column: 3,
				},
				End: token.Position{
					Offset: 21,
					Line:   1,
					Column: 22,
				},
			},
		},
		{
			"1e999",
			token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 5,
					Line:   1,
					Column: 6,
				},
			},
		},
		{
			"false && (1e999 > 0)",
			token.Span{
				Start: token.Position{
					Offset: 10,
					Line:   1,
					Column: 11,
				},
				End: token.Position{
					Offset: 15,
					Line:   1,
					Column: 16,
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			_, err := compileSource(tc.source)

			compileErr, ok := errors.AsType[*Error](err)
			if !ok {
				t.Fatalf("got error %v, want *Error", err)
			}

			if compileErr.Span != tc.want {
				t.Errorf("got span %+v, want %+v", compileErr.Span, tc.want)
			}

			numErr, ok := errors.AsType[*strconv.NumError](err)
			if !ok || numErr.Err != strconv.ErrRange {
				t.Errorf("got underlying error %v, want numeric range error", err)
			}
		})
	}
}

func TestLogicalErrorSpan(t *testing.T) {
	tests := []struct {
		source  string
		want    token.Span
		wantErr string
	}{
		{
			"1 && true",
			token.Span{
				Start: token.Position{
					Offset: 2,
					Line:   1,
					Column: 3,
				},
				End: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
			},
			"left operand must be boolean",
		},
		{
			"false || 1",
			token.Span{
				Start: token.Position{
					Offset: 6,
					Line:   1,
					Column: 7,
				},
				End: token.Position{
					Offset: 8,
					Line:   1,
					Column: 9,
				},
			},
			"right operand must be boolean",
		},
		{
			"true && missing",
			token.Span{
				Start: token.Position{
					Offset: 8,
					Line:   1,
					Column: 9,
				},
				End: token.Position{
					Offset: 15,
					Line:   1,
					Column: 16,
				},
			},
			`field "missing" not found`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			_, err = run(core.Item{})
			evalErr, ok := errors.AsType[*eval.Error](err)
			if !ok {
				t.Fatalf("got error %v, want *eval.Error", err)
			}

			if evalErr.Span != tc.want {
				t.Errorf("got span %+v, want %+v", evalErr.Span, tc.want)
			}

			if !strings.Contains(evalErr.Error(), tc.wantErr) {
				t.Errorf("got error %v, want %q", evalErr, tc.wantErr)
			}
		})
	}
}

func TestNegationEvaluationOverflow(t *testing.T) {
	// The inner minus makes the smallest valid int64. The outer minus runs
	// later and would produce a value one above the maximum.
	run, err := compileSource("-(-9223372036854775808)")
	if err != nil {
		t.Fatal(err)
	}

	_, err = run(core.Item{})
	if err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Errorf("got error %v, want negation overflow", err)
	}
}

func TestPrecisionErrorDoesNotExposeRecordValue(t *testing.T) {
	run, err := compileSource("id + 0.5")
	if err != nil {
		t.Fatal(err)
	}

	// Adding 0.5 requires a float64. This ID would lose precision, so the
	// error should point to the plus sign without revealing the ID.
	result, err := run(core.Item{"id": int64(9007199254740993)})
	evalErr, ok := errors.AsType[*eval.Error](err)
	if !ok {
		t.Fatalf("got error %v, want *eval.Error", err)
	}

	if result != nil {
		t.Error("expected no result on evaluation failure")
	}

	wantSpan := token.Span{
		Start: token.Position{
			Offset: 3,
			Line:   1,
			Column: 4,
		},
		End: token.Position{
			Offset: 4,
			Line:   1,
			Column: 5,
		},
	}

	if evalErr.Span != wantSpan {
		t.Errorf("got span %+v, want %+v", evalErr.Span, wantSpan)
	}

	if !strings.Contains(err.Error(), "int64") ||
		!strings.Contains(err.Error(), "precision") {
		t.Error("error should describe the type and precision loss")
	}

	if strings.Contains(err.Error(), "9007199254740993") {
		t.Error("error exposes the record value")
	}

	if errors.Unwrap(evalErr.Cause) == nil {
		t.Error("expected the underlying precision error to be wrapped")
	}
}

func TestUnaryErrorSpan(t *testing.T) {
	tests := []struct {
		source  string
		want    token.Span
		wantErr string
	}{
		{
			"!1",
			token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
			},
			"cannot apply !",
		},
		{
			"-(-9223372036854775808)",
			token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
			},
			"overflow",
		},
		{
			"-missing",
			token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 8,
					Line:   1,
					Column: 9,
				},
			},
			`field "missing" not found`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.source, func(t *testing.T) {
			run, err := compileSource(tc.source)
			if err != nil {
				t.Fatal(err)
			}

			_, err = run(core.Item{})
			evalErr, ok := errors.AsType[*eval.Error](err)
			if !ok {
				t.Fatalf("got error %v, want *eval.Error", err)
			}

			if evalErr.Span != tc.want {
				t.Errorf("got span %+v, want %+v", evalErr.Span, tc.want)
			}

			if !strings.Contains(evalErr.Error(), tc.wantErr) {
				t.Errorf("got error %v, want %q", evalErr, tc.wantErr)
			}
		})
	}
}

// compileSource lexes, parses, and compiles a complete expression.
func compileSource(source string) (core.EvalFunc, error) {
	tokens, err := lexer.Lex(source)
	if err != nil {
		return nil, err
	}

	c, err := parser.NewCursor(tokens)
	if err != nil {
		return nil, err
	}

	expr, err := parser.ParseExpression(c)
	if err != nil {
		return nil, err
	}

	_, err = c.Expect(token.EOF, "expected end of expression")
	if err != nil {
		return nil, err
	}
	return CompileExpression(expr)
}

// fuzzErrorSpan extracts a structured error's source span.
func fuzzErrorSpan(err error) (token.Span, bool) {
	compileErr, ok := errors.AsType[*Error](err)
	if ok {
		return compileErr.Span, true
	}

	evalErr, ok := errors.AsType[*eval.Error](err)
	if ok {
		return evalErr.Span, true
	}

	lexErr, ok := errors.AsType[*lexer.Error](err)
	if ok {
		return lexErr.Span, true
	}

	parseErr, ok := errors.AsType[*parser.Error](err)
	if ok {
		return parseErr.Span, true
	}

	return token.Span{}, false
}
