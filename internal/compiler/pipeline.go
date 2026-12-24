package compiler

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/token"
)

// CompilePipeline converts a parsed [ast.Pipeline] into a reusable [core.Plan],
// preserving the order of its stages.
//
// For example, the query:
//
//	where(age >= 18).select(name).take(5).count()
//
// produces three steps and a terminal operation:
//
//	Filter   → Keep records where age is at least 18.
//	Project  → Keep only the name field.
//	Limit    → Forward up to five records.
//	Count    → Return the number of records received.
//
// Stage names and arguments are checked during compilation. Checks that depend
// on individual records take place during execution.
//
// The pipeline must come from the parser. Manually constructed or modified
// trees may cause a panic. The tree must not be modified while it is being
// compiled.
func CompilePipeline(tree *ast.Pipeline) (*core.Plan, error) {
	if tree == nil || len(tree.Stages) == 0 {
		return nil, errors.New("pipeline must contain at least one stage")
	}

	steps := make([]core.Step, 0, len(tree.Stages))

	for i, stage := range tree.Stages {
		// A terminal operation produces a single result. No further stages can
		// follow it because there is no longer a stream of records to process.
		kind, hasTerminal := terminalKind(stage.Name.Lexeme)
		if hasTerminal {
			if i != len(tree.Stages)-1 {
				return nil, &Error{
					Cause:      errors.New("terminal must be last"),
					Span:       stage.Name.Span,
					Stage:      stage.Name.Lexeme,
					StageIndex: i + 1,
				}
			}

			var key core.EvalFunc

			switch kind {
			// Minimum and maximum operations need an expression that determines
			// which value to compare for each record.
			case core.Max, core.MaxBy, core.Min, core.MinBy:
				if len(stage.Args) != 1 {
					return nil, &Error{
						Cause:      fmt.Errorf("%s requires exactly one argument", stage.Name.Lexeme),
						Span:       stage.Name.Span,
						Stage:      stage.Name.Lexeme,
						StageIndex: i + 1,
					}
				}

				compiledKey, err := CompileExpression(stage.Args[0])
				if err != nil {
					return nil, contextualizeStageError(err, stage, i+1)
				}
				key = compiledKey

			default:
				if len(stage.Args) != 0 {
					return nil, &Error{
						Cause:      fmt.Errorf("%s requires no arguments", stage.Name.Lexeme),
						Span:       stage.Name.Span,
						Stage:      stage.Name.Lexeme,
						StageIndex: i + 1,
					}
				}
			}

			terminal := core.Terminal{
				Key:  key,
				Kind: kind,
				Span: stage.Range,
			}
			return core.NewTerminalPlan(steps, terminal), nil
		}

		step, err := compileStage(stage)
		if err != nil {
			return nil, contextualizeStageError(err, stage, i+1)
		}
		steps = append(steps, step)
	}
	return core.NewPlan(steps), nil
}

// compileCountStep reads the number of records that take or skip should use.
//
// The argument must be a non-negative integer literal that fits in an int64.
// For example, take(5) is valid, while take(age) and take(2 + 3) are rejected.
//
// The number is determined once during compilation.
func compileCountStep(stage ast.Stage, kind core.StepKind) (core.Step, error) {
	name := stage.Name.Lexeme

	if len(stage.Args) != 1 {
		return core.Step{}, &Error{
			Cause: fmt.Errorf("%s requires exactly one argument", name),
			Span:  stage.Name.Span,
		}
	}

	arg := stage.Args[0]
	unwrapped := unwrapGroups(arg)

	literal, ok := unwrapped.(*ast.Literal)
	if !ok || literal.Kind != token.Number || literal.Raw == "" {
		return core.Step{}, &Error{
			Cause: fmt.Errorf("%s requires a non-negative integer literal", name),
			Span:  unwrapped.Span(),
		}
	}

	// Check the original spelling so that values such as 2.0 and 2e0 are
	// rejected even though they represent whole numbers.
	for _, digit := range literal.Raw {
		if digit < '0' || digit > '9' {
			return core.Step{}, &Error{
				Cause: fmt.Errorf("%s requires a non-negative integer literal", name),
				Span:  unwrapped.Span(),
			}
		}
	}

	count, err := strconv.ParseInt(literal.Raw, 10, 64)
	if err != nil {
		compileErr := &Error{
			Cause: fmt.Errorf("invalid %s count: %w", name, err),
			Span:  literal.Range,
		}

		if errors.Is(err, strconv.ErrRange) {
			compileErr.Message = "integer literal exceeds int64 range"
		}
		return core.Step{}, compileErr
	}

	return core.Step{
		Kind:  kind,
		Limit: count,
		Span:  stage.Range,
	}, nil
}

// compileOrder prepares an orderBy or orderByDescending stage.
//
// The stage requires one expression that produces a value used to sort each
// record. This value is known as the sort key.
//
// For example, orderBy(age) uses the age field as its sort key, while
// orderBy(price * quantity) uses the calculated total.
func compileOrder(stage ast.Stage, kind core.StepKind) (core.Step, error) {
	if len(stage.Args) != 1 {
		return core.Step{}, &Error{
			Cause: fmt.Errorf("%s requires exactly one argument", stage.Name.Lexeme),
			Span:  stage.Name.Span,
		}
	}

	key, err := CompileExpression(stage.Args[0])
	if err != nil {
		return core.Step{}, err
	}

	return core.Step{
		Kind: kind,
		Key:  key,
		Span: stage.Range,
	}, nil
}

// compileSelect prepares the fields to include in each output record. Each
// selected field becomes a [core.Projection].
//
// The final part of a field path determines its output name. For example,
// select(address.city) produces a field named city.
//
// Duplicate output names are rejected. For example,
// select(home.city, work.city) would produce two fields named city.
func compileSelect(stage ast.Stage) (core.Step, error) {
	if len(stage.Args) == 0 {
		return core.Step{}, &Error{
			Cause: errors.New("select requires at least one argument"),
			Span:  stage.Name.Span,
		}
	}

	// Track output names rather than complete field paths because different
	// paths can produce the same output name.
	names := make(map[string]struct{}, len(stage.Args))
	projections := make([]core.Projection, 0, len(stage.Args))

	for _, arg := range stage.Args {
		unwrapped := unwrapGroups(arg)

		field, ok := unwrapped.(*ast.Field)
		if !ok {
			return core.Step{}, &Error{
				Cause: errors.New("select arguments must be field paths"),
				Span:  unwrapped.Span(),
			}
		}

		name := field.Parts[len(field.Parts)-1]
		_, exists := names[name]
		if exists {
			return core.Step{}, &Error{
				Cause: fmt.Errorf("duplicate projection name %q", name),
				Span:  unwrapped.Span(),
			}
		}

		names[name] = struct{}{}

		evaluate, err := CompileExpression(arg)
		if err != nil {
			return core.Step{}, err
		}

		projections = append(projections, core.Projection{
			Eval: evaluate,
			Name: name,
		})
	}

	return core.Step{
		Kind:       core.Project,
		Projection: projections,
		Span:       stage.Range,
	}, nil
}

// compileStage identifies a stage by name and calls the function responsible
// for compiling it into a [core.Step].
//
// Terminal operations are handled separately by [CompilePipeline]. An unknown
// stage name returns a compilation error.
func compileStage(stage ast.Stage) (core.Step, error) {
	switch stage.Name.Lexeme {
	case "select":
		return compileSelect(stage)

	case "skip":
		return compileCountStep(stage, core.Offset)

	case "take":
		return compileCountStep(stage, core.Limit)

	case "where":
		return compileWhere(stage)

	case "orderBy":
		return compileOrder(stage, core.SortAscending)

	case "orderByDescending":
		return compileOrder(stage, core.SortDescending)

	default:
		return core.Step{}, &Error{
			Cause: fmt.Errorf("unknown stage %q", stage.Name.Lexeme),
			Span:  stage.Name.Span,
		}
	}
}

// compileWhere prepares the condition used to decide whether each record should
// be kept.
//
// For example, where(age >= 18) keeps records for which the expression
// age >= 18 returns true.
//
// The condition is compiled once. The executor checks that it produces a
// boolean when each record is processed.
func compileWhere(stage ast.Stage) (core.Step, error) {
	if len(stage.Args) != 1 {
		return core.Step{}, &Error{
			Cause: errors.New("where requires exactly one argument"),
			Span:  stage.Name.Span,
		}
	}

	predicate, err := CompileExpression(stage.Args[0])
	if err != nil {
		return core.Step{}, err
	}

	return core.Step{
		Kind:      core.Filter,
		Predicate: predicate,
		Span:      stage.Range,
	}, nil
}

// contextualizeStageError adds the stage name and position to a compilation
// error.
//
// For example, an invalid function inside the second stage of a query can be
// reported with both the stage number and the location of the function.
//
// Existing compiler errors are copied so that the original error remains
// unchanged.
func contextualizeStageError(err error, stage ast.Stage, index int) *Error {
	compileErr, ok := errors.AsType[*Error](err)
	if ok {
		contextual := *compileErr
		contextual.Stage = stage.Name.Lexeme
		contextual.StageIndex = index
		return &contextual
	}

	return &Error{
		Cause:      err,
		Span:       stage.Name.Span,
		Stage:      stage.Name.Lexeme,
		StageIndex: index,
	}
}

// terminalKind returns the [core.TerminalKind] associated with a stage name and
// reports whether it is a terminal operation.
func terminalKind(name string) (core.TerminalKind, bool) {
	switch name {
	case "count":
		return core.Count, true

	case "first":
		return core.First, true

	case "last":
		return core.Last, true

	case "max":
		return core.Max, true

	case "maxBy":
		return core.MaxBy, true

	case "min":
		return core.Min, true

	case "minBy":
		return core.MinBy, true

	default:
		return 0, false
	}
}

// unwrapGroups looks through surrounding parentheses to find the expression
// inside them.
//
// For example, take((5)) should be checked using the same integer literal rules
// as take(5).
//
// The original syntax tree remains unchanged.
func unwrapGroups(expr ast.Expr) ast.Expr {
	for {
		group, ok := expr.(*ast.Group)
		if !ok {
			return expr
		}
		expr = group.Inner
	}
}
