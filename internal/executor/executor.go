package executor

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// Run executes a plan and joins all workers before returning. A nil End result
// completes the run, even if the caller is cancelled during finalisation.
func Run(ctx context.Context, plan *core.Plan, src core.Source, out core.Output) error {
	if ctx == nil {
		return errors.New("context is nil")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	if nilEndpoint(src) || nilEndpoint(out) {
		return errors.New("source or output is nil")
	}

	steps, err := validatePlan(plan)
	if err != nil {
		return err
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	err = out.Begin(runCtx, plan.ResultKind())
	if err != nil {
		return outputError(ctx, err)
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	var workers sync.WaitGroup
	current := startSource(runCtx, &workers, src)

	for i, step := range steps {
		switch step.Kind {
		case core.Filter:
			current = startFilter(runCtx, &workers, current, step, i+1)

		case core.Limit:
			current = startLimit(runCtx, &workers, current, step)

		case core.Project:
			current = startProject(runCtx, &workers, current, step, i+1)
		}
	}

	var runErr error

	for {
		result, open, err := receive(runCtx, current.events)
		if err != nil {
			runErr = err
			break
		}

		if !open {
			break
		}

		if result.err != nil {
			runErr = result.err
			break
		}

		err = out.WriteItem(runCtx, result.item)
		if err != nil {
			runErr = outputError(ctx, err)
			break
		}
	}

	current.stop()
	if runErr != nil || ctx.Err() != nil {
		cancel()
	}

	workers.Wait()

	if runErr != nil {
		return runErr
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	err = out.End(runCtx)
	if err != nil {
		return outputError(ctx, err)
	}
	return nil
}

// nilEndpoint also detects nil pointers stored inside interfaces.
func nilEndpoint(value any) bool {
	if value == nil {
		return true
	}

	ref := reflect.ValueOf(value)
	return ref.Kind() == reflect.Pointer && ref.IsNil()
}

func outputError(ctx context.Context, cause error) error {
	callerErr := ctx.Err()
	if callerErr != nil && cause == callerErr {
		return callerErr
	}

	return &Error{
		Cause: cause,
		Phase: "output",
	}
}

func validatePlan(plan *core.Plan) ([]core.Step, error) {
	if plan == nil {
		return nil, errors.New("plan is nil")
	}

	if plan.ResultKind() != core.Records {
		return nil, errors.New("unsupported result kind")
	}

	steps := plan.Steps()
	if len(steps) == 0 {
		return nil, errors.New("plan has no steps")
	}

	for i, step := range steps {
		switch step.Kind {
		case core.Filter:
			if step.Predicate == nil {
				return nil, fmt.Errorf("stage %d: missing predicate", i+1)
			}

		case core.Project:
			if len(step.Projection) == 0 {
				return nil, fmt.Errorf("stage %d: empty projection", i+1)
			}

			names := make(map[string]struct{}, len(step.Projection))

			for _, field := range step.Projection {
				if field.Name == "" || field.Eval == nil {
					return nil, fmt.Errorf("stage %d: invalid projection", i+1)
				}

				_, exists := names[field.Name]
				if exists {
					return nil, fmt.Errorf("stage %d: duplicate projection %q", i+1, field.Name)
				}

				names[field.Name] = struct{}{}
			}

		case core.Limit:
			if step.Limit < 0 {
				return nil, fmt.Errorf("stage %d: negative limit %d", i+1, step.Limit)
			}

		default:
			return nil, fmt.Errorf("stage %d: unsupported step kind %v", i+1, step.Kind)
		}
	}
	return steps, nil
}
