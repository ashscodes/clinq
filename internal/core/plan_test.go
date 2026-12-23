package core

import (
	"testing"

	"github.com/ashscodes/clinq/internal/token"
)

func TestPlanOwnsSteps(t *testing.T) {
	input := []Step{
		{
			Kind: Project,
			Projection: []Projection{
				{Name: "name"},
			},
		},
		{
			Kind:  Limit,
			Limit: 2,
		},
	}

	plan := NewPlan(input)

	input[0].Projection[0].Name = "changed"
	input[1].Limit = 99

	check := func() {
		t.Helper()

		steps := plan.Steps()
		if len(steps) != 2 || len(steps[0].Projection) != 1 {
			t.Fatalf("unexpected steps: %+v", steps)
		}

		if steps[0].Projection[0].Name != "name" || steps[1].Limit != 2 {
			t.Fatalf("plan was changed: %+v", steps)
		}
	}

	check()

	snapshot := plan.Steps()
	snapshot[0].Projection[0].Name = "changed again"
	snapshot[1].Limit = 100

	check()

	if plan.ResultKind() != Records {
		t.Fatalf("got result kind %v, want Records", plan.ResultKind())
	}
}

func TestTerminalPlanSnapshots(t *testing.T) {
	span := token.Span{
		Start: token.Position{Offset: 5},
		End:   token.Position{Offset: 10},
	}

	steps := []Step{
		{
			Kind: Project,
			Projection: []Projection{
				{Name: "id"},
			},
		},
	}

	terminal := Terminal{
		Key: func(item Item) (any, error) {
			return item["id"], nil
		},
		Kind: Min,
		Span: span,
	}

	plan := NewTerminalPlan(steps, terminal)

	steps[0].Projection[0].Name = "changed"

	check := func() {
		t.Helper()

		if plan.ResultKind() != Value {
			t.Fatalf("got result kind %v, want Value", plan.ResultKind())
		}

		gotSteps := plan.Steps()
		if len(gotSteps) != 1 || gotSteps[0].Projection[0].Name != "id" {
			t.Fatalf("steps changed: %+v", gotSteps)
		}

		got, ok := plan.Terminal()
		if !ok || got.Kind != Min || got.Span != span || got.Key == nil {
			t.Fatalf("terminal changed: %+v, present=%t", got, ok)
		}

		value, err := got.Key(Item{"id": int64(7)})
		if err != nil || value != int64(7) {
			t.Fatalf("key returned %v, %v; want 7, nil", value, err)
		}
	}

	check()

	stepSnapshot := plan.Steps()
	stepSnapshot[0].Projection[0].Name = "changed again"

	check()

	recordPlan := NewPlan(nil)
	_, ok := recordPlan.Terminal()
	if ok || recordPlan.ResultKind() != Records {
		t.Fatal("record plan unexpectedly has a terminal")
	}

	terminalOnly := NewTerminalPlan(nil, Terminal{Kind: Count})
	if terminalOnly.ResultKind() != Value || len(terminalOnly.Steps()) != 0 {
		t.Fatal("terminal-only plan has the wrong result or steps")
	}
}
