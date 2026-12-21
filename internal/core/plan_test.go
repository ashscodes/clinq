package core

import "testing"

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
