package compiler

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/token"
)

// CompilePipeline converts a parsed pipeline into a reusable execution plan,
// preserving the original order of its stages.
//
// Each stage and its arguments are validated during compilation. Checks that
// depend on individual record values are deferred until execution.
//
// The pipeline must come from the parser. Manually constructed or modified
// trees are not validated and may cause a panic. Callers must not modify the
// tree during compilation.
func CompilePipeline(tree *ast.Pipeline) (*core.Plan, error) {
	if tree == nil || len(tree.Stages) == 0 {
		return nil, errors.New("pipeline must contain at least one stage")
	}

	steps := make([]core.Step, 0, len(tree.Stages))

	for i, stage := range tree.Stages {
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

// compileCountStep compiles a non-negative integer literal for take or skip.
// The count must fit within int64; calculated expressions are not accepted.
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

// compileOrder compiles the expression used to determine the order of records.
// Both ascending and descending ordering require exactly one expression.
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

// compileSelect compiles one or more field paths into projections. The final
// part of each field path determines its output name.
//
// For example, address.city produces an output field named city. Duplicate
// output names are rejected during compilation.
func compileSelect(stage ast.Stage) (core.Step, error) {
	if len(stage.Args) == 0 {
		return core.Step{}, &Error{
			Cause: errors.New("select requires at least one argument"),
			Span:  stage.Name.Span,
		}
	}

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

// compileStage identifies a pipeline stage by name and delegates compilation to
// the appropriate function.
//
// It distinguishes between recognised stages that are not yet supported and
// unknown stage names.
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

// compileWhere compiles a single expression into a predicate used to filter
// records.
//
// The executor checks that the predicate returns a boolean when it evaluates
// each record.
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

// contextualizeStageError adds the stage name and index to a compilation error
// while preserving the location of the expression that caused it.
//
// Existing compiler errors are copied to avoid modifying the original.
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

// terminalKind identifies a supported terminal operation by name.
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

// unwrapGroups removes surrounding parentheses from an expression so that its
// underlying type can be checked during compilation.
func unwrapGroups(expr ast.Expr) ast.Expr {
	for {
		group, ok := expr.(*ast.Group)
		if !ok {
			return expr
		}
		expr = group.Inner
	}
}
