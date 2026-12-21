package compiler

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/token"
)

// CompilePipeline compiles a pipeline produced by the parser. Manually
// constructed or modified trees are not validated and may panic. Callers must
// not modify the tree during compilation.
func CompilePipeline(tree *ast.Pipeline) (*core.Plan, error) {
	if tree == nil || len(tree.Stages) == 0 {
		return nil, errors.New("pipeline must contain at least one stage")
	}

	steps := make([]core.Step, 0, len(tree.Stages))

	for i, stage := range tree.Stages {
		step, err := compileStage(stage)
		if err != nil {
			compileErr, ok := errors.AsType[*Error](err)
			if ok {
				contextual := *compileErr
				contextual.Stage = stage.Name.Lexeme
				contextual.StageIndex = i + 1
				return nil, &contextual
			}

			return nil, &Error{
				Cause:      err,
				Span:       stage.Name.Span,
				Stage:      stage.Name.Lexeme,
				StageIndex: i + 1,
			}
		}
		steps = append(steps, step)
	}
	return core.NewPlan(steps), nil
}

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

func compileStage(stage ast.Stage) (core.Step, error) {
	switch stage.Name.Lexeme {
	case "select":
		return compileSelect(stage)

	case "take":
		return compileTake(stage)

	case "where":
		return compileWhere(stage)

	case "count",
		"first",
		"last",
		"max",
		"maxBy",
		"min",
		"minBy",
		"orderBy",
		"orderByDescending",
		"skip":

		return core.Step{}, &Error{
			Cause: fmt.Errorf("unsupported stage %q", stage.Name.Lexeme),
			Span:  stage.Name.Span,
		}

	default:
		return core.Step{}, &Error{
			Cause: fmt.Errorf("unknown stage %q", stage.Name.Lexeme),
			Span:  stage.Name.Span,
		}
	}
}

func compileTake(stage ast.Stage) (core.Step, error) {
	if len(stage.Args) != 1 {
		return core.Step{}, &Error{
			Cause: errors.New("take requires exactly one argument"),
			Span:  stage.Name.Span,
		}
	}

	arg := stage.Args[0]
	unwrapped := unwrapGroups(arg)
	literal, ok := unwrapped.(*ast.Literal)
	if !ok || literal.Kind != token.Number || literal.Raw == "" {
		return core.Step{}, &Error{
			Cause: errors.New("take requires a non-negative integer literal"),
			Span:  unwrapped.Span(),
		}
	}

	for _, digit := range literal.Raw {
		if digit < '0' || digit > '9' {
			return core.Step{}, &Error{
				Cause: errors.New("take requires a non-negative integer literal"),
				Span:  unwrapped.Span(),
			}
		}
	}

	count, err := strconv.ParseInt(literal.Raw, 10, 64)
	if err != nil {
		compileErr := &Error{
			Cause: fmt.Errorf("invalid take count: %w", err),
			Span:  literal.Range,
		}

		if errors.Is(err, strconv.ErrRange) {
			compileErr.Message = "integer literal exceeds int64 range"
		}
		return core.Step{}, compileErr
	}

	return core.Step{
		Kind:  core.Limit,
		Limit: count,
		Span:  stage.Range,
	}, nil
}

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

func unwrapGroups(expr ast.Expr) ast.Expr {
	for {
		group, ok := expr.(*ast.Group)
		if !ok {
			return expr
		}
		expr = group.Inner
	}
}
