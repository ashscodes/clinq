package compiler

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/lexer"
	"github.com/ashscodes/clinq/internal/parser"
	"github.com/ashscodes/clinq/internal/token"
)

func FuzzCompilePipeline(f *testing.F) {
	seeds := []string{
		"where(age >= 18).select(name).take(2)",
		"select((address.city))",
		"take(0).where(unknown())",
		"select(home.city, work.city)",
		"take(9223372036854775808)",
		"count()",
		"where(",
		"skip((2)).take(1)",
		"first()",
		"skip(1).last()",
		"first().last()",
		"last(1)",
		"min(score)",
		"max(score * 2)",
		"minBy(score)",
		"skip(1).maxBy(score)",
		"min()",
		"max(score).first()",
		"orderBy(score)",
		"orderByDescending(score * 2).take(1)",
		"orderBy(score).min(score)",
		"orderBy()",
	}

	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, source string) {
		tokens, err := lexer.Lex(source)
		if err != nil {
			return
		}

		tree, err := parser.ParsePipeline(tokens)
		if err != nil {
			return
		}

		// Compiling the same tree twice should produce matching plans or
		// report the same problem at the same location.
		first, firstErr := CompilePipeline(tree)
		second, secondErr := CompilePipeline(tree)

		if (firstErr == nil) != (secondErr == nil) {
			t.Fatalf("inconsistent errors: %v and %v", firstErr, secondErr)
		}

		if firstErr != nil {
			if first != nil || second != nil {
				t.Fatal("compilation returned a partial plan")
			}

			var firstCompileErr, secondCompileErr *Error
			if !errors.As(firstErr, &firstCompileErr) ||
				!errors.As(secondErr, &secondCompileErr) {
				t.Fatalf("expected compiler errors: %v and %v", firstErr, secondErr)
			}

			if firstErr.Error() != secondErr.Error() ||
				firstCompileErr.Stage != secondCompileErr.Stage ||
				firstCompileErr.StageIndex != secondCompileErr.StageIndex ||
				firstCompileErr.Span != secondCompileErr.Span {
				t.Fatalf("inconsistent errors: %v and %v", firstErr, secondErr)
			}

			index := firstCompileErr.StageIndex - 1
			if index < 0 || index >= len(tree.Stages) {
				t.Fatalf("invalid stage index: %d", firstCompileErr.StageIndex)
			}

			stage := tree.Stages[index]
			span := firstCompileErr.Span
			if firstCompileErr.Stage != stage.Name.Lexeme ||
				span.Start.Offset < stage.Range.Start.Offset ||
				span.End.Offset > stage.Range.End.Offset ||
				span.End.Offset <= span.Start.Offset {
				t.Fatalf("invalid error context: %+v", firstCompileErr)
			}
			return
		}

		if first == nil || second == nil {
			t.Fatal("successful compilation returned a nil plan")
		}

		last := tree.Stages[len(tree.Stages)-1]
		wantKey := false
		wantTerminal := true

		var wantTerminalKind core.TerminalKind

		switch last.Name.Lexeme {
		case "count":
			wantTerminalKind = core.Count

		case "first":
			wantTerminalKind = core.First

		case "last":
			wantTerminalKind = core.Last

		case "max":
			wantTerminalKind = core.Max
			wantKey = true

		case "maxBy":
			wantTerminalKind = core.MaxBy
			wantKey = true

		case "min":
			wantTerminalKind = core.Min
			wantKey = true

		case "minBy":
			wantTerminalKind = core.MinBy
			wantKey = true

		default:
			wantTerminal = false
		}

		wantKind := core.Records
		wantSteps := len(tree.Stages)

		if wantTerminal {
			wantKind = core.Value
			wantSteps--
		}

		for _, plan := range []*core.Plan{first, second} {
			if plan.ResultKind() != wantKind {
				t.Fatalf("got result kind %v, want %v", plan.ResultKind(), wantKind)
			}

			terminal, ok := plan.Terminal()
			if ok != wantTerminal {
				t.Fatalf("terminal present=%t, want %t", ok, wantTerminal)
			}

			if wantTerminal {
				wantArgs := 0
				if wantKey {
					wantArgs = 1
				}

				if len(last.Args) != wantArgs ||
					terminal.Kind != wantTerminalKind ||
					(terminal.Key != nil) != wantKey ||
					terminal.Span != last.Range {
					t.Fatalf("invalid terminal: %+v", terminal)
				}
			}
		}

		firstSteps := first.Steps()
		secondSteps := second.Steps()
		if len(firstSteps) != wantSteps || len(secondSteps) != wantSteps {
			t.Fatal("step count does not match transformation stages")
		}

		ungroup := func(expr ast.Expr) ast.Expr {
			for {
				group, ok := expr.(*ast.Group)
				if !ok {
					return expr
				}
				expr = group.Inner
			}
		}

		for i, stage := range tree.Stages[:wantSteps] {
			for _, step := range []core.Step{firstSteps[i], secondSteps[i]} {
				if step.Span != stage.Range {
					t.Fatalf("unexpected span for step %d", i+1)
				}

				switch stage.Name.Lexeme {
				case "orderBy", "orderByDescending":
					wantSortKind := core.SortAscending
					if stage.Name.Lexeme == "orderByDescending" {
						wantSortKind = core.SortDescending
					}

					if len(stage.Args) != 1 || step.Kind != wantSortKind || step.Key == nil {
						t.Fatalf("invalid ordering step: %+v", step)
					}

				case "where":
					if len(stage.Args) != 1 || step.Kind != core.Filter ||
						step.Predicate == nil {
						t.Fatalf("invalid filter step: %+v", step)
					}

				case "select":
					if len(stage.Args) == 0 || step.Kind != core.Project ||
						len(step.Projection) != len(stage.Args) {
						t.Fatalf("invalid projection step: %+v", step)
					}

					names := make(map[string]bool)
					for j, arg := range stage.Args {
						field, ok := ungroup(arg).(*ast.Field)
						if !ok || len(field.Parts) == 0 {
							t.Fatalf("invalid projection argument: %#v", arg)
						}

						name := field.Parts[len(field.Parts)-1]
						if names[name] {
							t.Fatalf("duplicate projection name %q", name)
						}
						names[name] = true

						if step.Projection[j].Name != name || step.Projection[j].Eval == nil {
							t.Fatalf("invalid projection: %+v", step.Projection[j])
						}
					}

				case "skip", "take":
					wantKind := core.Limit
					if stage.Name.Lexeme == "skip" {
						wantKind = core.Offset
					}

					if len(stage.Args) != 1 || step.Kind != wantKind {
						t.Fatalf("invalid count step: %+v", step)
					}

					literal, ok := ungroup(stage.Args[0]).(*ast.Literal)
					if !ok || literal.Kind != token.Number ||
						literal.Raw == "" || strings.Trim(literal.Raw, "0123456789") != "" {
						t.Fatalf("invalid count argument: %#v", stage.Args[0])
					}

					count, err := strconv.ParseInt(literal.Raw, 10, 64)
					if err != nil || step.Limit != count {
						t.Fatalf("invalid count: got %d, parsed %d, error %v",
							step.Limit, count, err)
					}

				default:
					t.Fatalf("unsupported stage compiled: %q", stage.Name.Lexeme)
				}
			}
		}
	})
}

func TestCompilePipelineComplete(t *testing.T) {
	tree := parsePipeline(t, "where(age >= 18).select(name).take(2)")
	plan, err := CompilePipeline(tree)
	if err != nil {
		t.Fatal(err)
	}

	if plan == nil || plan.ResultKind() != core.Records {
		t.Fatal("expected a record plan")
	}

	steps := plan.Steps()
	if len(steps) != 3 {
		t.Fatalf("got %d steps, want 3", len(steps))
	}

	for i, kind := range []core.StepKind{core.Filter, core.Project, core.Limit} {
		if steps[i].Kind != kind || steps[i].Span != tree.Stages[i].Range {
			t.Fatalf("unexpected step %d: %+v", i+1, steps[i])
		}
	}

	fields := steps[1].Projection
	if steps[0].Predicate == nil ||
		len(fields) != 1 ||
		fields[0].Name != "name" ||
		fields[0].Eval == nil ||
		steps[2].Limit != 2 {
		t.Fatalf("unexpected step configuration: %+v", steps)
	}

	for _, tt := range []struct {
		age  int64
		want bool
	}{
		{
			age:  18,
			want: true,
		},
		{
			age:  17,
			want: false,
		},
	} {
		item := core.Item{"age": tt.age, "name": "Sam"}
		got, err := steps[0].Predicate(item)
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Fatalf("age %d: got %v, want %v", tt.age, got, tt.want)
		}

		name, err := fields[0].Eval(item)
		if err != nil || name != "Sam" {
			t.Fatalf("projection returned %v, %v", name, err)
		}
	}
}

func TestCompilePipelineConcurrentReuse(t *testing.T) {
	tree := parsePipeline(t, "where(active).select((address.city)).take(2)")
	plan, err := CompilePipeline(tree)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		active bool
		city   string
	}{
		{
			name:   "first",
			active: true,
			city:   "York",
		},
		{
			name:   "second",
			active: false,
			city:   "Bath",
		},
		{
			name:   "third",
			active: true,
			city:   "Leeds",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			item := core.Item{
				"active":  tt.active,
				"address": map[string]any{"city": tt.city},
			}

			for range 100 {
				steps := plan.Steps()
				if len(steps) != 3 || len(steps[1].Projection) != 1 {
					t.Fatalf("unexpected steps: %+v", steps)
				}

				if steps[1].Projection[0].Name != "city" || steps[2].Limit != 2 {
					t.Fatalf("snapshot was changed: %+v", steps)
				}

				keep, err := steps[0].Predicate(item)
				if err != nil || keep != tt.active {
					t.Fatalf("predicate returned %v, %v", keep, err)
				}

				city, err := steps[1].Projection[0].Eval(item)
				if err != nil || city != tt.city {
					t.Fatalf("projection returned %v, %v", city, err)
				}

				steps[1].Projection[0].Name = "changed"
				steps[2].Limit = 99
			}
		})
	}
}

func TestCompilePipelineConsecutiveLimits(t *testing.T) {
	tree := parsePipeline(t, "take(0).take(2)")
	plan, err := CompilePipeline(tree)
	if err != nil {
		t.Fatal(err)
	}

	steps := plan.Steps()
	if len(steps) != 2 {
		t.Fatalf("got %d steps, want 2", len(steps))
	}

	for i, want := range []int64{0, 2} {
		if steps[i].Kind != core.Limit || steps[i].Limit != want {
			t.Fatalf("unexpected step %d: %+v", i+1, steps[i])
		}
	}
}

func TestCompilePipelineCount(t *testing.T) {
	// The plan stores count separately from the steps that feed it. A query
	// containing only count() therefore has zero steps.
	tests := []struct {
		source    string
		wantSteps int
	}{
		{
			source:    "count()",
			wantSteps: 0,
		},
		{
			source:    "skip(1).count()",
			wantSteps: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			if plan.ResultKind() != core.Value {
				t.Fatalf("got result kind %v, want Value", plan.ResultKind())
			}

			steps := plan.Steps()
			if len(steps) != tt.wantSteps {
				t.Fatalf("got %d steps, want %d", len(steps), tt.wantSteps)
			}

			if tt.wantSteps == 1 && steps[0].Kind != core.Offset {
				t.Fatalf("got step %+v, want offset", steps[0])
			}

			terminal, ok := plan.Terminal()
			if !ok {
				t.Fatal("terminal missing")
			}

			last := tree.Stages[len(tree.Stages)-1]
			if terminal.Kind != core.Count || terminal.Key != nil || terminal.Span != last.Range {
				t.Fatalf("unexpected terminal: %+v", terminal)
			}
		})
	}
}

func TestCompilePipelineCountErrors(t *testing.T) {
	tests := []struct {
		source    string
		wantCause string
		stage     int
	}{
		{
			source:    "count(1)",
			wantCause: "count requires no arguments",
			stage:     0,
		},
		{
			source:    "count().take(1)",
			wantCause: "terminal must be last",
			stage:     0,
		},
		{
			source:    "count().count()",
			wantCause: "terminal must be last",
			stage:     0,
		},
		{
			source:    "where(true).count().skip(1)",
			wantCause: "terminal must be last",
			stage:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)

			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			stage := tree.Stages[tt.stage]
			if compileErr.Stage != "count" ||
				compileErr.StageIndex != tt.stage+1 ||
				compileErr.Span != stage.Name.Span {
				t.Fatalf("unexpected error context: %+v", compileErr)
			}

			if !strings.Contains(compileErr.Cause.Error(), tt.wantCause) {
				t.Fatalf("got cause %q, want %q", compileErr.Cause, tt.wantCause)
			}
		})
	}
}

func TestCompilePipelineDefersRecordChecks(t *testing.T) {
	// Calling the predicate directly bypasses the executor. The lookup
	// for "missing" still fails, but the predicate can return 1 because
	// the executor normally checks that the result is a boolean.
	tests := []struct {
		source  string
		want    any
		wantErr bool
	}{
		{
			source:  "where(missing)",
			wantErr: true,
		},
		{
			source: "where(1)",
			want:   int64(1),
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			got, err := plan.Steps()[0].Predicate(core.Item{})
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an evaluation error")
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %v, %v; want %v, nil", got, err, tt.want)
			}
		})
	}
}

func TestCompilePipelineErrorContext(t *testing.T) {
	_, err := compileSource("unknown()")
	var standalone *Error
	if !errors.As(err, &standalone) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if standalone.Stage != "" || standalone.StageIndex != 0 {
		t.Fatalf("unexpected standalone context: %+v", standalone)
	}

	if err.Error() != `unknown function "unknown" at line 1, column 1` {
		t.Fatalf("unexpected standalone error: %v", err)
	}

	tree := parsePipeline(t, "take(0).where(unknown())")
	plan, err := CompilePipeline(tree)
	if plan != nil {
		t.Fatal("expected no plan on error")
	}

	var compileErr *Error
	if !errors.As(err, &compileErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if compileErr.Stage != "where" || compileErr.StageIndex != 2 {
		t.Fatalf("unexpected stage context: %+v", compileErr)
	}

	if compileErr.Span.Start.Offset != 14 || compileErr.Span.End.Offset != 21 {
		t.Fatalf("unexpected error span: %+v", compileErr.Span)
	}

	if err.Error() != `stage 2 (where): unknown function "unknown" at line 1, column 15` {
		t.Fatalf("unexpected pipeline error: %v", err)
	}

	if errors.Unwrap(err) == nil {
		t.Fatal("expected an underlying cause")
	}
}

func TestCompilePipelineExtrema(t *testing.T) {
	tests := []struct {
		query     string
		wantKind  core.TerminalKind
		wantKey   any
		wantSteps int
	}{
		{
			query:    "min(score)",
			wantKind: core.Min,
			wantKey:  int64(3),
		},
		{
			query:    "max(score)",
			wantKind: core.Max,
			wantKey:  int64(3),
		},
		{
			query:    "minBy(score)",
			wantKind: core.MinBy,
			wantKey:  int64(3),
		},
		{
			query:    "maxBy(score)",
			wantKind: core.MaxBy,
			wantKey:  int64(3),
		},
		{
			query:    "max(score * 2)",
			wantKind: core.Max,
			wantKey:  int64(6),
		},
		{
			query:     "select(score).minBy(score)",
			wantKind:  core.MinBy,
			wantKey:   int64(3),
			wantSteps: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			tree := parsePipeline(t, tt.query)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			if plan.ResultKind() != core.Value {
				t.Fatalf("got result kind %v, want Value", plan.ResultKind())
			}

			steps := plan.Steps()
			if len(steps) != tt.wantSteps {
				t.Fatalf("got %d steps, want %d", len(steps), tt.wantSteps)
			}

			terminal, ok := plan.Terminal()
			if !ok {
				t.Fatal("terminal missing")
			}

			last := tree.Stages[len(tree.Stages)-1]
			if terminal.Kind != tt.wantKind ||
				terminal.Key == nil ||
				terminal.Span != last.Range {
				t.Fatalf("unexpected terminal: %+v", terminal)
			}

			got, err := terminal.Key(core.Item{"score": int64(3)})
			if err != nil {
				t.Fatal(err)
			}

			if got != tt.wantKey {
				t.Fatalf("got key %v, want %v", got, tt.wantKey)
			}
		})
	}
}

func TestCompilePipelineExtremaErrors(t *testing.T) {
	tests := []struct {
		query     string
		wantCause string
		highlight string
		stage     int
	}{
		{
			query:     "min()",
			wantCause: "min requires exactly one argument",
		},
		{
			query:     "max()",
			wantCause: "max requires exactly one argument",
		},
		{
			query:     "minBy()",
			wantCause: "minBy requires exactly one argument",
		},
		{
			query:     "maxBy()",
			wantCause: "maxBy requires exactly one argument",
		},
		{
			query:     "min(age, score)",
			wantCause: "min requires exactly one argument",
		},
		{
			query:     "maxBy(age, score)",
			wantCause: "maxBy requires exactly one argument",
		},
		{
			query:     "min(age).take(1)",
			wantCause: "terminal must be last",
		},
		{
			query:     "where(true).maxBy(age).first()",
			wantCause: "terminal must be last",
			stage:     1,
		},
		{
			query:     "take(0).max(unknown(age))",
			wantCause: "unknown function",
			highlight: "unknown",
			stage:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			tree := parsePipeline(t, tt.query)
			plan, err := CompilePipeline(tree)

			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			stage := tree.Stages[tt.stage]
			if compileErr.Stage != stage.Name.Lexeme ||
				compileErr.StageIndex != tt.stage+1 {
				t.Fatalf("unexpected error context: %+v", compileErr)
			}

			if tt.highlight == "" {
				if compileErr.Span != stage.Name.Span {
					t.Fatalf("got span %+v, want stage name", compileErr.Span)
				}
			} else {
				start := strings.Index(tt.query, tt.highlight)
				end := start + len(tt.highlight)
				if compileErr.Span.Start.Offset != start ||
					compileErr.Span.End.Offset != end {
					t.Fatalf("unexpected error span: %+v", compileErr.Span)
				}
			}

			if !strings.Contains(compileErr.Cause.Error(), tt.wantCause) {
				t.Fatalf("got cause %q, want %q", compileErr.Cause, tt.wantCause)
			}
		})
	}
}

func TestCompilePipelineFirstLast(t *testing.T) {
	tests := []struct {
		query     string
		wantKind  core.TerminalKind
		wantSteps []core.StepKind
	}{
		{
			query:    "first()",
			wantKind: core.First,
		},
		{
			query:    "last()",
			wantKind: core.Last,
		},
		{
			query:     "skip(1).first()",
			wantKind:  core.First,
			wantSteps: []core.StepKind{core.Offset},
		},
		{
			query:     "take(2).last()",
			wantKind:  core.Last,
			wantSteps: []core.StepKind{core.Limit},
		},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			tree := parsePipeline(t, tt.query)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			if plan.ResultKind() != core.Value {
				t.Fatalf("got result kind %v, want Value", plan.ResultKind())
			}

			steps := plan.Steps()
			if len(steps) != len(tt.wantSteps) {
				t.Fatalf("got %d steps, want %d", len(steps), len(tt.wantSteps))
			}

			for i, kind := range tt.wantSteps {
				if steps[i].Kind != kind {
					t.Fatalf("step %d: got %v, want %v", i+1, steps[i].Kind, kind)
				}
			}

			terminal, ok := plan.Terminal()
			if !ok {
				t.Fatal("terminal missing")
			}

			last := tree.Stages[len(tree.Stages)-1]
			if terminal.Kind != tt.wantKind || terminal.Key != nil || terminal.Span != last.Range {
				t.Fatalf("unexpected terminal: %+v", terminal)
			}
		})
	}
}

func TestCompilePipelineFirstLastErrors(t *testing.T) {
	tests := []struct {
		query     string
		wantCause string
		stage     int
	}{
		{
			query:     "first(1)",
			wantCause: "first requires no arguments",
		},
		{
			query:     "last(1, 2)",
			wantCause: "last requires no arguments",
		},
		{
			query:     "first().last()",
			wantCause: "terminal must be last",
		},
		{
			query:     "last().take(1)",
			wantCause: "terminal must be last",
		},
		{
			query:     "where(true).first().skip(1)",
			wantCause: "terminal must be last",
			stage:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			tree := parsePipeline(t, tt.query)
			plan, err := CompilePipeline(tree)

			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			stage := tree.Stages[tt.stage]
			if compileErr.Stage != stage.Name.Lexeme ||
				compileErr.StageIndex != tt.stage+1 ||
				compileErr.Span != stage.Name.Span {
				t.Fatalf("unexpected error context: %+v", compileErr)
			}

			if !strings.Contains(compileErr.Cause.Error(), tt.wantCause) {
				t.Fatalf("got cause %q, want %q", compileErr.Cause, tt.wantCause)
			}
		})
	}
}

func TestCompilePipelineGroupedErrorSpans(t *testing.T) {
	// Extra parentheses should leave the error pointing at the expression
	// inside them. In the first case both paths would create a field named
	// city, so the second path causes the conflict.
	tests := []struct {
		source    string
		highlight string
	}{
		{"select(home.city, (work.city))", "work.city"},
		{"select((lower(name)))", "lower(name)"},
		{"take((2.0))", "2.0"},
		{"take((age))", "age"},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			start := strings.Index(tt.source, tt.highlight)
			end := start + len(tt.highlight)
			if compileErr.Span.Start.Offset != start || compileErr.Span.End.Offset != end {
				t.Fatalf("got span [%d, %d), want [%d, %d)",
					compileErr.Span.Start.Offset, compileErr.Span.End.Offset, start, end)
			}
		})
	}
}

func TestCompilePipelineGroupedTakeOverflow(t *testing.T) {
	tokens, err := lexer.Lex("take((9223372036854775808))")
	if err != nil {
		t.Fatal(err)
	}

	tree, err := parser.ParsePipeline(tokens)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := CompilePipeline(tree)
	if plan != nil {
		t.Fatal("expected no plan on error")
	}

	var compileErr *Error
	if !errors.As(err, &compileErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if compileErr.Span != tokens[3].Span {
		t.Fatalf("got span %+v, want %+v", compileErr.Span, tokens[3].Span)
	}

	if !errors.Is(err, strconv.ErrRange) {
		t.Fatalf("got error %v, want strconv.ErrRange", err)
	}
}

func TestCompilePipelineIndependentOfAST(t *testing.T) {
	tree := parsePipeline(t, "where(active).select((address.city)).take(2)")
	plan, err := CompilePipeline(tree)
	if err != nil {
		t.Fatal(err)
	}

	predicateField, ok := tree.Stages[0].Args[0].(*ast.Field)
	if !ok {
		t.Fatal("expected predicate field")
	}

	group, ok := tree.Stages[1].Args[0].(*ast.Group)
	if !ok {
		t.Fatal("expected grouped projection")
	}

	projectionField, ok := group.Inner.(*ast.Field)
	if !ok {
		t.Fatal("expected projection field")
	}

	// Change the original field paths after compilation. The plan must still
	// read active and address.city from the record.
	predicateField.Parts[0] = "changed"
	projectionField.Parts[0] = "changed"
	projectionField.Parts[1] = "changed"

	steps := plan.Steps()
	item := core.Item{
		"active":  true,
		"address": map[string]any{"city": "York"},
	}

	keep, err := steps[0].Predicate(item)
	if err != nil || keep != true {
		t.Fatalf("predicate returned %v, %v", keep, err)
	}

	city, err := steps[1].Projection[0].Eval(item)
	if err != nil || city != "York" {
		t.Fatalf("projection returned %v, %v", city, err)
	}
}

func TestCompilePipelineOrdering(t *testing.T) {
	tests := []struct {
		query     string
		wantKind  core.StepKind
		wantKey   any
		result    core.ResultKind
		stage     int
		wantSteps int
	}{
		{
			query:     "orderBy(score)",
			wantKind:  core.SortAscending,
			wantKey:   int64(3),
			result:    core.Records,
			wantSteps: 1,
		},
		{
			query:     "orderByDescending(score * 2)",
			wantKind:  core.SortDescending,
			wantKey:   int64(6),
			result:    core.Records,
			wantSteps: 1,
		},
		{
			query:     "where(true).orderBy(score).first()",
			wantKind:  core.SortAscending,
			wantKey:   int64(3),
			result:    core.Value,
			stage:     1,
			wantSteps: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			tree := parsePipeline(t, tt.query)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			if plan.ResultKind() != tt.result {
				t.Fatalf("got result kind %v, want %v", plan.ResultKind(), tt.result)
			}

			steps := plan.Steps()
			if len(steps) != tt.wantSteps {
				t.Fatalf("got %d steps, want %d", len(steps), tt.wantSteps)
			}

			step := steps[tt.stage]
			if step.Kind != tt.wantKind || step.Key == nil ||
				step.Span != tree.Stages[tt.stage].Range {
				t.Fatalf("unexpected ordering step: %+v", step)
			}

			got, err := step.Key(core.Item{"score": int64(3)})
			if err != nil {
				t.Fatal(err)
			}

			if got != tt.wantKey {
				t.Fatalf("got key %v, want %v", got, tt.wantKey)
			}
		})
	}
}

func TestCompilePipelineOrderingErrors(t *testing.T) {
	tests := []struct {
		query     string
		wantCause string
		highlight string
		stage     int
	}{
		{
			query:     "orderBy()",
			wantCause: "orderBy requires exactly one argument",
		},
		{
			query:     "orderByDescending()",
			wantCause: "orderByDescending requires exactly one argument",
		},
		{
			query:     "orderBy(score, name)",
			wantCause: "orderBy requires exactly one argument",
		},
		{
			query:     "orderByDescending(score, name)",
			wantCause: "orderByDescending requires exactly one argument",
		},
		{
			query:     "take(0).orderBy(unknown(score))",
			wantCause: "unknown function",
			highlight: "unknown",
			stage:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			tree := parsePipeline(t, tt.query)
			plan, err := CompilePipeline(tree)

			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			stage := tree.Stages[tt.stage]
			if compileErr.Stage != stage.Name.Lexeme ||
				compileErr.StageIndex != tt.stage+1 {
				t.Fatalf("unexpected error context: %+v", compileErr)
			}

			if tt.highlight == "" {
				if compileErr.Span != stage.Name.Span {
					t.Fatalf("got span %+v, want stage name", compileErr.Span)
				}
			} else {
				start := strings.Index(tt.query, tt.highlight)
				end := start + len(tt.highlight)
				if compileErr.Span.Start.Offset != start ||
					compileErr.Span.End.Offset != end {
					t.Fatalf("unexpected error span: %+v", compileErr.Span)
				}
			}

			if !strings.Contains(compileErr.Cause.Error(), tt.wantCause) {
				t.Fatalf("got cause %q, want %q", compileErr.Cause, tt.wantCause)
			}
		})
	}
}

func TestCompilePipelineOversizedTakeDiagnostic(t *testing.T) {
	// A very long number makes it easy to spot an error that repeats the
	// entire input. Callers should still be able to find the range error and
	// the location of the number.
	digits := strings.Repeat("9", 5000)
	tokens, err := lexer.Lex("take(" + digits + ")")
	if err != nil {
		t.Fatal(err)
	}

	tree, err := parser.ParsePipeline(tokens)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := CompilePipeline(tree)
	if plan != nil {
		t.Fatal("expected no plan on error")
	}

	var compileErr *Error
	if !errors.As(err, &compileErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if !errors.Is(err, strconv.ErrRange) {
		t.Fatalf("got error %v, want strconv.ErrRange", err)
	}

	if compileErr.Span != tokens[2].Span {
		t.Fatalf("got span %+v, want %+v", compileErr.Span, tokens[2].Span)
	}

	message := err.Error()
	if len(message) > 200 || strings.Contains(message, digits) {
		t.Fatalf("diagnostic is too long: %d bytes", len(message))
	}

	if !strings.HasPrefix(message, "stage 1 (take): ") ||
		!strings.Contains(message, "line 1, column 6") {
		t.Fatalf("missing stage or location: %q", message)
	}
}

func TestCompilePipelinePreservesStageOrder(t *testing.T) {
	tests := []struct {
		source string
		want   []core.StepKind
	}{
		{
			source: "take(2).where(active)",
			want:   []core.StepKind{core.Limit, core.Filter},
		},
		{
			source: "where(active).take(2)",
			want:   []core.StepKind{core.Filter, core.Limit},
		},
		{
			source: "take(0).select(name)",
			want:   []core.StepKind{core.Limit, core.Project},
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			steps := plan.Steps()
			if len(steps) != len(tt.want) {
				t.Fatalf("got %d steps, want %d", len(steps), len(tt.want))
			}

			for i, want := range tt.want {
				if steps[i].Kind != want {
					t.Fatalf("step %d: got kind %v, want %v", i+1, steps[i].Kind, want)
				}
			}
		})
	}
}

func TestCompilePipelineProjectionBeforeFilter(t *testing.T) {
	tree := parsePipeline(t, "select(name).where(age > 18)")
	plan, err := CompilePipeline(tree)
	if err != nil {
		t.Fatal(err)
	}

	steps := plan.Steps()
	if len(steps) != 2 || steps[0].Kind != core.Project || steps[1].Kind != core.Filter {
		t.Fatalf("unexpected steps: %+v", steps)
	}

	// The filter receives only the fields kept by select. Moving the filter
	// ahead of select would allow it to see age and change the result.
	projected := core.Item{"name": "Sam"}
	_, err = steps[1].Predicate(projected)
	if err == nil {
		t.Fatal("expected an error for the missing age field")
	}
}

func TestCompilePipelineProjectionNames(t *testing.T) {
	tests := []struct {
		source string
		want   [][]string
	}{
		{"select(name, Name)", [][]string{{"name", "Name"}}},
		{"select(name).select(name)", [][]string{{"name"}, {"name"}}},
		{"select(((address.city)))", [][]string{{"city"}}},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			steps := plan.Steps()
			if len(steps) != len(tt.want) {
				t.Fatalf("got %d steps, want %d", len(steps), len(tt.want))
			}

			for i, names := range tt.want {
				fields := steps[i].Projection
				if steps[i].Kind != core.Project || len(fields) != len(names) {
					t.Fatalf("unexpected step %d: %+v", i+1, steps[i])
				}

				for j, name := range names {
					if fields[j].Name != name || fields[j].Eval == nil {
						t.Fatalf("unexpected projection %d: %+v", j+1, fields[j])
					}
				}
			}
		})
	}
}

func TestCompilePipelineRequiresStages(t *testing.T) {
	trees := []*ast.Pipeline{
		nil,
		{},
	}

	for _, tree := range trees {
		plan, err := CompilePipeline(tree)
		if err == nil || plan != nil {
			t.Fatalf("got plan %v and error %v; want no plan and an error", plan, err)
		}
	}
}

func TestCompilePipelineSelect(t *testing.T) {
	tree := parsePipeline(t, "where(active).select((address.city), name)")
	plan, err := CompilePipeline(tree)
	if err != nil {
		t.Fatal(err)
	}

	steps := plan.Steps()
	if len(steps) != 2 || steps[1].Kind != core.Project {
		t.Fatalf("unexpected steps: %+v", steps)
	}

	if steps[1].Span != tree.Stages[1].Range {
		t.Fatalf("unexpected projection span: %+v", steps[1].Span)
	}

	fields := steps[1].Projection
	if len(fields) != 2 ||
		fields[0].Name != "city" ||
		fields[1].Name != "name" {
		t.Fatalf("unexpected projections: %+v", fields)
	}

	item := core.Item{
		"address": map[string]any{
			"city": "York",
		},
		"city": "London",
		"name": "Sam",
	}

	for i, want := range []string{"York", "Sam"} {
		if fields[i].Eval == nil {
			t.Fatalf("projection %d has no evaluator", i)
		}

		got, err := fields[i].Eval(item)
		if err != nil {
			t.Fatal(err)
		}

		if got != want {
			t.Fatalf("projection %d: got %v, want %q", i, got, want)
		}
	}
}

func TestCompilePipelineSelectArityContext(t *testing.T) {
	tree := parsePipeline(t, "where(active).select()")
	plan, err := CompilePipeline(tree)
	if plan != nil {
		t.Fatal("expected no plan on error")
	}

	var compileErr *Error
	if !errors.As(err, &compileErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if compileErr.Stage != "select" || compileErr.StageIndex != 2 ||
		compileErr.Span != tree.Stages[1].Name.Span {
		t.Fatalf("unexpected error context: %+v", compileErr)
	}
}

func TestCompilePipelineSelectErrors(t *testing.T) {
	tests := []struct {
		source    string
		wantError string
		first     int
		last      int
	}{
		{
			source:    "select()",
			wantError: "at least one argument",
			first:     0,
			last:      0,
		},
		{
			source:    "select(name, name)",
			wantError: "duplicate projection name",
			first:     4,
			last:      4,
		},
		{
			source:    "select(lower(name))",
			wantError: "field paths",
			first:     2,
			last:      5,
		},
		{
			source:    "where(active).select(home.city, work.city)",
			wantError: "duplicate projection name",
			first:     11,
			last:      13,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tokens, err := lexer.Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			tree, err := parser.ParsePipeline(tokens)
			if err != nil {
				t.Fatal(err)
			}

			plan, err := CompilePipeline(tree)
			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("got error %q, want %q", err, tt.wantError)
			}

			wantStart := tokens[tt.first].Span.Start
			wantEnd := tokens[tt.last].Span.End
			if compileErr.Span.Start != wantStart || compileErr.Span.End != wantEnd {
				t.Fatalf("got span %+v, want [%+v, %+v)",
					compileErr.Span, wantStart, wantEnd)
			}
		})
	}
}

func TestCompilePipelineSkip(t *testing.T) {
	tests := []struct {
		source string
		want   int64
	}{
		{"skip(0)", 0},
		{"skip((2))", 2},
		{"skip(9223372036854775807)", 9223372036854775807},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			steps := plan.Steps()
			if len(steps) != 1 || steps[0].Kind != core.Offset {
				t.Fatalf("unexpected steps: %+v", steps)
			}

			if steps[0].Limit != tt.want || steps[0].Span != tree.Stages[0].Range {
				t.Fatalf("unexpected offset step: %+v", steps[0])
			}
		})
	}
}

func TestCompilePipelineSkipErrors(t *testing.T) {
	tests := []struct {
		source    string
		stageSpan bool
		wantRange bool
	}{
		{
			source:    "skip()",
			stageSpan: true,
		},
		{
			source:    "skip(1, 2)",
			stageSpan: true,
		},
		{source: "skip(2e0)"},
		{source: "skip(-1)"},
		{source: "skip(age)"},
		{source: "skip(1 + 1)"},
		{source: "where(true).skip(1.0)"},
		{source: "skip((2.0))"},
		{
			source:    "skip((9223372036854775808))",
			wantRange: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)

			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			index := len(tree.Stages) - 1
			stage := tree.Stages[index]

			if compileErr.Stage != "skip" || compileErr.StageIndex != index+1 {
				t.Fatalf("unexpected stage context: %+v", compileErr)
			}

			if !strings.Contains(compileErr.Cause.Error(), "skip") {
				t.Fatalf("error does not identify skip: %v", compileErr.Cause)
			}

			wantSpan := stage.Name.Span
			if !tt.stageSpan {
				wantSpan = unwrapGroups(stage.Args[0]).Span()
			}

			if compileErr.Span != wantSpan {
				t.Fatalf("got span %+v, want %+v", compileErr.Span, wantSpan)
			}

			if errors.Is(err, strconv.ErrRange) != tt.wantRange {
				t.Fatalf("got error %v; want range error: %t", err, tt.wantRange)
			}
		})
	}
}

func TestCompilePipelineTake(t *testing.T) {
	tests := []struct {
		source string
		want   int64
	}{
		{"take(0)", 0},
		{"take((2))", 2},
		{"take(9223372036854775807)", 9223372036854775807},
		{"take(((0)))", 0},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if err != nil {
				t.Fatal(err)
			}

			steps := plan.Steps()
			if len(steps) != 1 || steps[0].Kind != core.Limit {
				t.Fatalf("unexpected steps: %+v", steps)
			}

			if steps[0].Limit != tt.want || steps[0].Span != tree.Stages[0].Range {
				t.Fatalf("unexpected limit step: %+v", steps[0])
			}
		})
	}
}

func TestCompilePipelineTakeErrors(t *testing.T) {
	tests := []struct {
		source    string
		stageSpan bool
		wantRange bool
	}{
		{
			source:    "take()",
			stageSpan: true,
		},
		{
			source:    "take(1,2)",
			stageSpan: true,
		},
		{source: "take(2.0)"},
		{source: "take(2e0)"},
		{source: "take(-0)"},
		{source: "take(age)"},
		{source: "take(1+1)"},
		{
			source:    "take(9223372036854775808)",
			wantRange: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			wantSpan := tree.Stages[0].Name.Span
			if !tt.stageSpan {
				wantSpan = tree.Stages[0].Args[0].Span()
			}

			if compileErr.Span != wantSpan {
				t.Fatalf("got span %+v, want %+v", compileErr.Span, wantSpan)
			}

			if tt.wantRange && !errors.Is(err, strconv.ErrRange) {
				t.Fatalf("got error %v, want strconv.ErrRange", err)
			}
		})
	}
}

func TestCompilePipelineUnsupportedStages(t *testing.T) {
	tests := []struct {
		source    string
		wantError string
		stage     int // Zero-based index into tree.Stages.
	}{
		{
			source:    "unknown()",
			wantError: "unknown stage",
			stage:     0,
		},
		{
			source:    "Where(x)",
			wantError: "unknown stage",
			stage:     0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tree := parsePipeline(t, tt.source)
			plan, err := CompilePipeline(tree)
			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("got error %q, want %q", err, tt.wantError)
			}

			stage := tree.Stages[tt.stage]
			if compileErr.Stage != stage.Name.Lexeme ||
				compileErr.StageIndex != tt.stage+1 ||
				compileErr.Span != stage.Name.Span {
				t.Fatalf("unexpected error context: %+v", compileErr)
			}
		})
	}
}

func TestCompilePipelineValidatesShortCircuitOperand(t *testing.T) {
	// The compiler checks function names even when the condition would
	// always skip the call during execution.
	tokens, err := lexer.Lex("where(false && unknown())")
	if err != nil {
		t.Fatal(err)
	}

	tree, err := parser.ParsePipeline(tokens)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := CompilePipeline(tree)
	if plan != nil {
		t.Fatal("expected no plan on error")
	}

	var compileErr *Error
	if !errors.As(err, &compileErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if compileErr.Stage != "where" || compileErr.StageIndex != 1 {
		t.Fatalf("unexpected stage context: %+v", compileErr)
	}

	if compileErr.Span != tokens[4].Span {
		t.Fatalf("got span %+v, want %+v", compileErr.Span, tokens[4].Span)
	}

	if !strings.Contains(err.Error(), "unknown function") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCompilePipelineWhere(t *testing.T) {
	tree := parsePipeline(t, "where(age >= 18)")
	plan, err := CompilePipeline(tree)
	if err != nil {
		t.Fatal(err)
	}

	if plan == nil || plan.ResultKind() != core.Records {
		t.Fatal("expected a record plan")
	}

	steps := plan.Steps()
	if len(steps) != 1 {
		t.Fatalf("got %d steps, want 1", len(steps))
	}

	if steps[0].Kind != core.Filter || steps[0].Span != tree.Stages[0].Range {
		t.Fatalf("unexpected step: %+v", steps[0])
	}

	if steps[0].Predicate == nil {
		t.Fatal("filter has no predicate")
	}

	for _, tt := range []struct {
		age  int64
		want bool
	}{
		{age: 18, want: true},
		{age: 17, want: false},
	} {
		got, err := steps[0].Predicate(core.Item{"age": tt.age})
		if err != nil {
			t.Fatal(err)
		}

		if got != tt.want {
			t.Fatalf("age %d: got %v, want %v", tt.age, got, tt.want)
		}
	}
}

func TestCompilePipelineWhereErrors(t *testing.T) {
	tests := []struct {
		source    string
		wantError string
		wantToken int
	}{
		{
			source:    "where()",
			wantError: "exactly one argument",
			wantToken: 0,
		},
		{
			source:    "where(a,b)",
			wantError: "exactly one argument",
			wantToken: 0,
		},
		{
			source:    "where(unknown())",
			wantError: "unknown function",
			wantToken: 2,
		},
		{
			source:    "where(a).where(unknown())",
			wantError: "unknown function",
			wantToken: 7,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tokens, err := lexer.Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			tree, err := parser.ParsePipeline(tokens)
			if err != nil {
				t.Fatal(err)
			}

			plan, err := CompilePipeline(tree)
			if plan != nil {
				t.Fatal("expected no plan on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("got error %q, want %q", err, tt.wantError)
			}

			if compileErr.Span != tokens[tt.wantToken].Span {
				t.Fatalf("got span %+v, want %+v", compileErr.Span, tokens[tt.wantToken].Span)
			}
		})
	}
}

func TestOversizedExpressionLiteralDiagnostics(t *testing.T) {
	digits := strings.Repeat("9", 5000)
	tests := []struct {
		name   string
		source string
	}{
		{
			name:   "integer",
			source: digits,
		},
		{
			name:   "float",
			source: digits + ".0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, err := compileSource(tt.source)
			if run != nil {
				t.Fatal("expected no evaluator on error")
			}

			var compileErr *Error
			if !errors.As(err, &compileErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if !errors.Is(err, strconv.ErrRange) {
				t.Fatalf("got error %v, want strconv.ErrRange", err)
			}

			if compileErr.Stage != "" || compileErr.StageIndex != 0 {
				t.Fatalf("unexpected stage context: %+v", compileErr)
			}

			if compileErr.Span.Start.Offset != 0 ||
				compileErr.Span.End.Offset != len(tt.source) {
				t.Fatalf("unexpected span: %+v", compileErr.Span)
			}

			message := err.Error()
			if len(message) > 200 || strings.Contains(message, tt.source) {
				t.Fatalf("diagnostic is too long: %d bytes", len(message))
			}

			if !strings.Contains(message, "line 1, column 1") {
				t.Fatalf("missing location: %q", message)
			}
		})
	}
}

func parsePipeline(t testing.TB, source string) *ast.Pipeline {
	t.Helper()

	tokens, err := lexer.Lex(source)
	if err != nil {
		t.Fatal(err)
	}

	tree, err := parser.ParsePipeline(tokens)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}
