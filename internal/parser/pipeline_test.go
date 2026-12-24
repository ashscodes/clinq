package parser

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/lexer"
	"github.com/ashscodes/clinq/internal/token"
)

func FuzzPipeline(f *testing.F) {
	seeds := []string{
		"where(age >= 18).select(name).take(2)",
		`where(contains(lower(name), "x,y")).select(address.city, name)`,
		"where(active)\n  .take(2)",
		"where(x)..take(1)",
		"where(x).take(",
		string([]byte{0xff}),
		"where(" + strings.Repeat("(", 300) + "x" + strings.Repeat(")", 300) + ")",
	}

	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, source string) {
		tokens, err := lexer.Lex(source)
		if err != nil {
			return
		}

		tree, err := ParsePipeline(tokens)
		if err != nil {
			if tree != nil {
				t.Fatalf("error returned with partial tree: %#v", tree)
			}

			var parseErr *Error
			if !errors.As(err, &parseErr) {
				t.Fatalf("got error %v, want Error", err)
			}

			start := parseErr.Span.Start.Offset
			end := parseErr.Span.End.Offset
			if start < 0 || end < start || end > len(source) {
				t.Fatalf("invalid error span: %+v", parseErr.Span)
			}
			return
		}

		if tree == nil || len(tree.Stages) == 0 {
			t.Fatal("successful parse returned no stages")
		}

		// EOF can follow trailing whitespace. The pipeline ends at the
		// closing parenthesis of the last stage, one token before EOF.
		wantRange := token.Span{
			Start: tokens[0].Span.Start,
			End:   tokens[len(tokens)-2].Span.End,
		}

		if tree.Range != wantRange {
			t.Fatalf("got pipeline span %+v, want %+v", tree.Range, wantRange)
		}

		previousEnd := tree.Range.Start.Offset
		for _, stage := range tree.Stages {
			start := stage.Range.Start.Offset
			end := stage.Range.End.Offset
			if start < previousEnd ||
				end <= start ||
				end > tree.Range.End.Offset {
				t.Fatalf("invalid stage span: %+v", stage.Range)
			}

			if stage.Range.Start != stage.Name.Span.Start {
				t.Fatalf("stage starts before its name: %+v", stage)
			}

			for _, arg := range stage.Args {
				if arg == nil {
					t.Fatal("stage contains a nil argument")
				}

				span := arg.Span()
				if span.Start.Offset < start ||
					span.End.Offset > end ||
					span.End.Offset <= span.Start.Offset {
					t.Fatalf("argument span %+v outside stage %+v", span, stage.Range)
				}
			}
			previousEnd = end
		}

		if tree.Stages[len(tree.Stages)-1].Range.End != tree.Range.End {
			t.Fatal("pipeline does not end at its last stage")
		}
	})
}

func TestParseNestedArguments(t *testing.T) {
	// The whole contains call is one argument to where. In select,
	// the dot belongs to the field path and the comma separates fields.
	tokens, err := lexer.Lex(`where(contains(lower(name), "x,y")).select(address.city, name)`)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParsePipeline(tokens)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Stages) != 2 ||
		len(got.Stages[0].Args) != 1 ||
		len(got.Stages[1].Args) != 2 {
		t.Fatalf("unexpected stage arguments: %#v", got.Stages)
	}

	contains, ok := got.Stages[0].Args[0].(*ast.Call)
	if !ok ||
		contains.Name.Lexeme != "contains" ||
		len(contains.Args) != 2 {
		t.Fatalf("unexpected where argument: %#v", got.Stages[0].Args[0])
	}

	lower, ok := contains.Args[0].(*ast.Call)
	if !ok ||
		lower.Name.Lexeme != "lower" ||
		len(lower.Args) != 1 {
		t.Fatalf("unexpected first contains argument: %#v", contains.Args[0])
	}

	address, ok := got.Stages[1].Args[0].(*ast.Field)
	if !ok || !reflect.DeepEqual(address.Parts, []string{"address", "city"}) {
		t.Fatalf("unexpected first select argument: %#v", got.Stages[1].Args[0])
	}
}

func TestParseMultilineChain(t *testing.T) {
	// The name unknown is deliberate. The parser checks the structure
	// of the query and leaves the compiler to check the stage name.
	source := " \nunknown()\n  .select(address.city, name) \n"
	tokens, err := lexer.Lex(source)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParsePipeline(tokens)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Stages) != 2 {
		t.Fatalf("got %d stages, want 2", len(got.Stages))
	}

	if got.Stages[0].Name.Lexeme != "unknown" || len(got.Stages[0].Args) != 0 {
		t.Fatalf("unexpected first stage: %#v", got.Stages[0])
	}

	if got.Stages[1].Name.Lexeme != "select" || len(got.Stages[1].Args) != 2 {
		t.Fatalf("unexpected second stage: %#v", got.Stages[1])
	}

	wantRange := token.Span{
		Start: token.Position{
			Offset: 2,
			Line:   2,
			Column: 1,
		},
		End: token.Position{
			Offset: 41,
			Line:   3,
			Column: 30,
		},
	}

	if got.Range != wantRange {
		t.Fatalf("got pipeline span %+v, want %+v", got.Range, wantRange)
	}

	wantSecondStart := token.Position{
		Offset: 15,
		Line:   3,
		Column: 4,
	}

	if got.Stages[1].Range.Start != wantSecondStart {
		t.Fatalf("got second stage start %+v, want %+v",
			got.Stages[1].Range.Start, wantSecondStart)
	}
}

func TestParseStageChain(t *testing.T) {
	tokens, err := lexer.Lex("where(active).take(2)")
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParsePipeline(tokens)
	if err != nil {
		t.Fatal(err)
	}

	span := func(first, last int) token.Span {
		return token.Span{
			Start: tokens[first].Span.Start,
			End:   tokens[last].Span.End,
		}
	}

	want := &ast.Pipeline{
		Range: span(0, 8),
		Stages: []ast.Stage{
			{
				Name:  tokens[0],
				Range: span(0, 3),
				Args: []ast.Expr{
					&ast.Field{
						Parts: []string{"active"},
						Range: tokens[2].Span,
					},
				},
			},
			{
				Name:  tokens[5],
				Range: span(5, 8),
				Args: []ast.Expr{
					&ast.Literal{
						Kind:  token.Number,
						Raw:   "2",
						Range: tokens[7].Span,
					},
				},
			},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func TestParseSyntaxErrors(t *testing.T) {
	tests := []struct {
		name      string
		source    string
		wantStart int
		wantEnd   int
	}{
		{
			name:      "empty",
			source:    "",
			wantStart: 0,
			wantEnd:   0,
		},
		{
			name:      "leading dot",
			source:    ".where(x)",
			wantStart: 0,
			wantEnd:   1,
		},
		{
			name:      "trailing dot",
			source:    "where(x).",
			wantStart: 9,
			wantEnd:   9,
		},
		{
			name:      "repeated dot",
			source:    "where(x)..take(1)",
			wantStart: 9,
			wantEnd:   10,
		},
		{
			name:      "missing separator",
			source:    "where(x) take(1)",
			wantStart: 9,
			wantEnd:   13,
		},
		{
			name:      "missing expression",
			source:    "where(age > )",
			wantStart: 12,
			wantEnd:   13,
		},
		{
			name:      "trailing comma",
			source:    "select(name,)",
			wantStart: 12,
			wantEnd:   13,
		},
		{
			name:      "missing closing parenthesis",
			source:    "where((active)",
			wantStart: 14,
			wantEnd:   14,
		},
		{
			name:      "unfinished later stage",
			source:    "unknown().take(",
			wantStart: 15,
			wantEnd:   15,
		},
		{
			name:      "unary plus",
			source:    "take(+1)",
			wantStart: 5,
			wantEnd:   6,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens, err := lexer.Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			got, err := ParsePipeline(tokens)
			if got != nil {
				t.Fatalf("got partial tree: %#v", got)
			}

			var parseErr *Error
			if !errors.As(err, &parseErr) {
				t.Fatalf("got error %v, want Error", err)
			}

			start := parseErr.Span.Start.Offset
			end := parseErr.Span.End.Offset
			if start != tt.wantStart || end != tt.wantEnd {
				t.Fatalf("got span [%d, %d), want [%d, %d)",
					start, end, tt.wantStart, tt.wantEnd)
			}
		})
	}
}
