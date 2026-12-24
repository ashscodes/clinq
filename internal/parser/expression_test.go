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

// FuzzExpression checks parser errors and successful AST spans.
func FuzzExpression(f *testing.F) {
	seeds := []string{
		"",
		"age + 5 > 30 && active",
		`contains(lower(name), "x,y")`,
		"a+b*c",
		"a+",
		"()",
		"f(a,)",
		"a.b()",
		string([]byte{0xff}),
	}

	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, source string) {
		expr, err := parseAll(source)
		if err != nil {
			if expr != nil {
				t.Fatalf("error returned with partial tree: %#v", expr)
			}

			parseErr, ok := errors.AsType[*Error](err)
			if ok {
				start := parseErr.Span.Start.Offset
				end := parseErr.Span.End.Offset
				if start < 0 || end < start || end > len(source) {
					t.Fatalf("parser error has invalid span %+v", parseErr.Span)
				}
			}
			return
		}

		if expr == nil {
			t.Fatal("successful parse returned nil")
		}

		// Keep the parent's position with each expression. For example, the
		// range for a function call must include all of its arguments.
		type entry struct {
			expr      ast.Expr
			parent    token.Span
			hasParent bool
		}

		stack := []entry{{expr: expr}}

		for len(stack) > 0 {
			last := len(stack) - 1
			item := stack[last]
			stack = stack[:last]

			current := item.expr
			if current == nil {
				t.Fatal("tree contains a nil expression")
			}

			span := current.Span()
			start := span.Start.Offset
			end := span.End.Offset
			if start < 0 || end <= start || end > len(source) {
				t.Fatalf("node %T has invalid span %+v", current, span)
			}
			if item.hasParent && (start < item.parent.Start.Offset || end > item.parent.End.Offset) {
				t.Fatalf("node %T span %+v is outside parent %+v", current, span, item.parent)
			}

			push := func(child ast.Expr) {
				stack = append(stack, entry{
					expr:      child,
					parent:    span,
					hasParent: true,
				})
			}
			checkOperator := func(operator token.Token) {
				opStart := operator.Span.Start.Offset
				opEnd := operator.Span.End.Offset
				if opStart < start || opEnd <= opStart || opEnd > end {
					t.Fatalf("operator span %+v is outside expression %+v", operator.Span, span)
				}
			}

			switch node := current.(type) {
			case *ast.Binary:
				checkOperator(node.Operator)
				push(node.Left)
				push(node.Right)

			case *ast.Call:
				for _, arg := range node.Args {
					push(arg)
				}

			case *ast.Field, *ast.Literal:

			case *ast.Group:
				push(node.Inner)

			case *ast.Unary:
				checkOperator(node.Operator)
				push(node.Operand)

			default:
				t.Fatalf("unexpected node type %T", current)
			}
		}
	})
}

func TestParseAddition(t *testing.T) {
	tokens, err := lexer.Lex("age + 5")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	next := c.Peek()
	if next.Kind != token.EOF {
		t.Fatalf("unexpected trailing token: %+v", next)
	}

	want := &ast.Binary{
		Left: &ast.Field{
			Range: tokens[0].Span,
			Parts: []string{"age"},
		},
		Operator: tokens[1],
		Range: token.Span{
			Start: tokens[0].Span.Start,
			End:   tokens[2].Span.End,
		},
		Right: &ast.Literal{
			Range: tokens[2].Span,
			Kind:  token.Number,
			Raw:   "5",
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func TestParseAllPreservesLexerError(t *testing.T) {
	got, err := parseAll("=")

	_, ok := errors.AsType[*lexer.Error](err)
	if !ok {
		t.Fatalf("got error %v, want *lexer.Error", err)
	}

	if got != nil {
		t.Fatalf("got partial tree: %#v", got)
	}
}

func TestParseAllRejectsTrailingTokens(t *testing.T) {
	tests := []struct {
		source     string
		wantOffset int
	}{
		{
			source:     "a b",
			wantOffset: 2,
		},
		{
			source:     "a.b()",
			wantOffset: 3,
		},
		{
			source:     "f().x",
			wantOffset: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			got, err := parseAll(tt.source)

			var parseErr *Error
			if !errors.As(err, &parseErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if got != nil {
				t.Fatalf("got partial tree: %#v", got)
			}

			if parseErr.Span.Start.Offset != tt.wantOffset {
				t.Errorf("got offset %d, want %d", parseErr.Span.Start.Offset, tt.wantOffset)
			}
		})
	}
}

func TestParseBinaryPrecedence(t *testing.T) {
	// The expected parentheses show how the parser groups each expression.
	// For example, multiplication takes priority over addition, while
	// repeated subtraction groups from left to right.
	tests := []struct {
		source string
		want   string
	}{
		{
			source: "a-b-c",
			want:   "((a-b)-c)",
		},
		{
			source: "a+b*c",
			want:   "(a+(b*c))",
		},
		{
			source: "a/b%c",
			want:   "((a/b)%c)",
		},
		{
			source: "a&&b||c",
			want:   "((a&&b)||c)",
		},
		{
			source: "a==b<c",
			want:   "(a==(b<c))",
		},
		{
			source: "a!=b",
			want:   "(a!=b)",
		},
		{
			source: "a<=b>=c",
			want:   "((a<=b)>=c)",
		},
		{
			source: "a*-b",
			want:   "(a*(-b))",
		},
		{
			source: "a--b",
			want:   "(a-(-b))",
		},
		{
			source: "a+b==c&&d",
			want:   "(((a+b)==c)&&d)",
		},
		{
			source: "1 < age <30",
			want:   "((1<age)<30)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tokens, err := lexer.Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			c, err := NewCursor(tokens)
			if err != nil {
				t.Fatal(err)
			}

			got, err := ParseExpression(c)
			if err != nil {
				t.Fatal(err)
			}

			if c.Peek().Kind != token.EOF {
				t.Fatalf("unexpected trailing token: %+v", c.Peek())
			}

			gotShape := shape(t, got)
			if gotShape != tt.want {
				t.Errorf("got %s, want %s", gotShape, tt.want)
			}
		})
	}
}

func TestParseDoubleDot(t *testing.T) {
	got, err := parseAll("a..b")

	parseErr, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("got error %v, want *Error", err)
	}

	if got != nil {
		t.Fatalf("got partial tree: %#v", got)
	}

	want := token.Span{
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
	}

	if parseErr.Span != want {
		t.Errorf("got span %+v, want %+v", parseErr.Span, want)
	}
}

func TestParseEmptyCall(t *testing.T) {
	tokens, err := lexer.Lex("unknown()")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	call, ok := got.(*ast.Call)
	if !ok {
		t.Fatalf("got %T, want *ast.Call", got)
	}

	wantSpan := token.Span{
		Start: tokens[0].Span.Start,
		End:   tokens[2].Span.End,
	}

	if call.Name != tokens[0] ||
		len(call.Args) != 0 ||
		call.Span() != wantSpan {
		t.Fatalf("unexpected call: %+v", call)
	}

	if c.Peek().Kind != token.EOF {
		t.Fatalf("unexpected trailing token: %+v", c.Peek())
	}
}

func TestParseFieldPath(t *testing.T) {
	tokens, err := lexer.Lex("address.city.zip")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	want := &ast.Field{
		Parts: []string{"address", "city", "zip"},
		Range: token.Span{
			Start: tokens[0].Span.Start,
			End:   tokens[4].Span.End,
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	if c.Peek().Kind != token.EOF {
		t.Fatalf("unexpected trailing token: %+v", c.Peek())
	}
}

func TestParseGroup(t *testing.T) {
	tokens, err := lexer.Lex("(a+b)*c")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	want := &ast.Binary{
		Range: token.Span{
			Start: tokens[0].Span.Start,
			End:   tokens[6].Span.End,
		},
		Operator: tokens[5],
		Left: &ast.Group{
			Range: token.Span{
				Start: tokens[0].Span.Start,
				End:   tokens[4].Span.End,
			},
			Inner: &ast.Binary{
				Range: token.Span{
					Start: tokens[1].Span.Start,
					End:   tokens[3].Span.End,
				},
				Operator: tokens[2],
				Left: &ast.Field{
					Range: tokens[1].Span,
					Parts: []string{"a"},
				},
				Right: &ast.Field{
					Range: tokens[3].Span,
					Parts: []string{"b"},
				},
			},
		},
		Right: &ast.Field{
			Range: tokens[6].Span,
			Parts: []string{"c"},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	if c.Peek().Kind != token.EOF {
		t.Fatalf("unexpected trailing token: %+v", c.Peek())
	}
}

func TestParseInvalidCalls(t *testing.T) {
	tests := []struct {
		source     string
		errorIndex int
	}{
		{
			source:     "f(a,)",
			errorIndex: 4,
		},
		{
			source:     "f(a b)",
			errorIndex: 3,
		},
		{
			source:     "f(",
			errorIndex: 2,
		},
		{
			source:     "f(a",
			errorIndex: 3,
		},
		{
			source:     "f(,a)",
			errorIndex: 2,
		},
		{
			source:     "f(a,,b)",
			errorIndex: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tokens, err := lexer.Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			c, err := NewCursor(tokens)
			if err != nil {
				t.Fatal(err)
			}

			got, err := ParseExpression(c)

			var parseErr *Error
			if !errors.As(err, &parseErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if got != nil {
				t.Fatalf("got partial tree: %#v", got)
			}

			if parseErr.Span != tokens[tt.errorIndex].Span {
				t.Errorf("got span %+v, want %+v", parseErr.Span, tokens[tt.errorIndex].Span)
			}

			if c.Peek() != tokens[tt.errorIndex] {
				t.Errorf("unexpected token consumed; next is %+v", c.Peek())
			}
		})
	}
}

func TestParseInvalidGroups(t *testing.T) {
	tests := []struct {
		source     string
		errorIndex int
	}{
		{
			source:     "()",
			errorIndex: 1,
		},
		{
			source:     "(a",
			errorIndex: 2,
		},
		{
			source:     "(a+)",
			errorIndex: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tokens, err := lexer.Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			c, err := NewCursor(tokens)
			if err != nil {
				t.Fatal(err)
			}

			got, err := ParseExpression(c)

			var parseErr *Error
			if !errors.As(err, &parseErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if got != nil {
				t.Fatalf("got partial tree: %#v", got)
			}

			if parseErr.Span != tokens[tt.errorIndex].Span {
				t.Errorf("got span %+v, want %+v", parseErr.Span, tokens[tt.errorIndex].Span)
			}

			if c.Peek() != tokens[tt.errorIndex] {
				t.Errorf("unexpected token consumed; next is %+v", c.Peek())
			}
		})
	}
}

func TestParseLeavesDelimiter(t *testing.T) {
	// Only a+b belongs to this expression. The caller needs the comma to
	// tell that another argument follows.
	tokens, err := lexer.Lex("a+b, c")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	if shape(t, got) != "(a+b)" {
		t.Fatalf("unexpected expression: %s", shape(t, got))
	}

	if c.Peek().Kind != token.Comma {
		t.Fatalf("got %+v, want comma", c.Peek())
	}

	c.Advance()
	got, err = ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	if shape(t, got) != "c" || c.Peek().Kind != token.EOF {
		t.Fatal("second expression did not end at EOF")
	}
}

func TestParseLiterals(t *testing.T) {
	tests := []struct {
		source string
		kind   token.Kind
	}{
		{
			source: `"hello"`,
			kind:   token.String,
		},
		{
			source: "true",
			kind:   token.True,
		},
		{
			source: "false",
			kind:   token.False,
		},
		{
			source: "null",
			kind:   token.Null,
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tokens, err := lexer.Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			c, err := NewCursor(tokens)
			if err != nil {
				t.Fatal(err)
			}

			got, err := ParseExpression(c)
			if err != nil {
				t.Fatal(err)
			}

			want := &ast.Literal{
				Kind:  tt.kind,
				Range: tokens[0].Span,
				Raw:   tt.source,
			}

			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v, want %#v", got, want)
			}

			if c.Peek().Kind != token.EOF {
				t.Fatalf("unexpected trailing token: %+v", c.Peek())
			}
		})
	}
}

func TestParseLongFieldPath(t *testing.T) {
	// All four names belong to one field path. Adding another name extends
	// the path without nesting another expression.
	got, err := parseAll("a.b.c.d")
	if err != nil {
		t.Fatal(err)
	}

	field, ok := got.(*ast.Field)
	if !ok {
		t.Fatalf("got %T, want *ast.Field", got)
	}

	want := []string{"a", "b", "c", "d"}
	if !reflect.DeepEqual(field.Parts, want) {
		t.Errorf("got parts %v, want %v", field.Parts, want)
	}
}

func TestParseMissingFieldSegment(t *testing.T) {
	tokens, err := lexer.Lex("address.")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseExpression(c)

	var parseErr *Error
	if !errors.As(err, &parseErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if got != nil {
		t.Fatalf("got partial tree: %#v", got)
	}

	if parseErr.Span != tokens[2].Span {
		t.Errorf("got span %+v, want %+v", parseErr.Span, tokens[2].Span)
	}
}

func TestParseMissingOperand(t *testing.T) {
	for _, source := range []string{"a+", "a+)"} {
		t.Run(source, func(t *testing.T) {
			tokens, err := lexer.Lex(source)
			if err != nil {
				t.Fatal(err)
			}

			c, err := NewCursor(tokens)
			if err != nil {
				t.Fatal(err)
			}

			got, err := ParseExpression(c)

			var parseErr *Error
			if !errors.As(err, &parseErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if got != nil {
				t.Fatalf("got partial tree: %#v", got)
			}

			if parseErr.Span != tokens[2].Span || c.Peek() != tokens[2] {
				t.Fatal("wrong error span or unexpected token consumed")
			}
		})
	}
}

func TestParseNegatedGroup(t *testing.T) {
	got, err := parseAll("-(a+b)*c")
	if err != nil {
		t.Fatal(err)
	}

	multiply, ok := got.(*ast.Binary)
	if !ok || multiply.Operator.Kind != token.Star {
		t.Fatalf("got %#v, want multiplication", got)
	}

	unary, ok := multiply.Left.(*ast.Unary)
	if !ok || unary.Operator.Kind != token.Minus {
		t.Fatalf("got %#v, want unary minus", multiply.Left)
	}

	group, ok := unary.Operand.(*ast.Group)
	if !ok {
		t.Fatalf("got %T, want group", unary.Operand)
	}

	addition, ok := group.Inner.(*ast.Binary)
	if !ok || addition.Operator.Kind != token.Plus {
		t.Fatalf("got %#v, want addition", group.Inner)
	}
}

func TestParseNegativeIntegerBoundary(t *testing.T) {
	// The digits alone exceed the largest int64. The compiler needs
	// the minus sign as well to recognise the smallest int64.
	got, err := parseAll("-9223372036854775808")
	if err != nil {
		t.Fatal(err)
	}

	unary, ok := got.(*ast.Unary)
	if !ok || unary.Operator.Kind != token.Minus {
		t.Fatalf("got %#v, want unary minus", got)
	}

	literal, ok := unary.Operand.(*ast.Literal)
	if !ok {
		t.Fatalf("got %T, want *ast.Literal", unary.Operand)
	}

	if literal.Kind != token.Number || literal.Raw != "9223372036854775808" {
		t.Errorf("unexpected literal: %+v", literal)
	}
}

func TestParseNestedCallArguments(t *testing.T) {
	got, err := parseAll("f(g(),h(a+b))")
	if err != nil {
		t.Fatal(err)
	}

	outer, ok := got.(*ast.Call)
	if !ok || outer.Name.Lexeme != "f" || len(outer.Args) != 2 {
		t.Fatalf("got %#v, want f with two arguments", got)
	}

	first, ok := outer.Args[0].(*ast.Call)
	if !ok || first.Name.Lexeme != "g" || len(first.Args) != 0 {
		t.Fatalf("got %#v, want g()", outer.Args[0])
	}

	second, ok := outer.Args[1].(*ast.Call)
	if !ok || second.Name.Lexeme != "h" || len(second.Args) != 1 {
		t.Fatalf("got %#v, want h with one argument", outer.Args[1])
	}

	argShape := shape(t, second.Args[0])
	if argShape != "(a+b)" {
		t.Errorf("got %s, want (a+b)", argShape)
	}
}

func TestParseNestedCallLeavesDelimiter(t *testing.T) {
	// The first comma separates the arguments to contains. The comma in
	// "x,y" is part of the string. Only the comma before active belongs to
	// the caller.
	tokens, err := lexer.Lex(`contains(lower(name), "x,y"), active)`)
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	want := &ast.Call{
		Name: tokens[0],
		Range: token.Span{
			Start: tokens[0].Span.Start,
			End:   tokens[8].Span.End,
		},
		Args: []ast.Expr{
			&ast.Call{
				Name: tokens[2],
				Range: token.Span{
					Start: tokens[2].Span.Start,
					End:   tokens[5].Span.End,
				},
				Args: []ast.Expr{
					&ast.Field{
						Parts: []string{"name"},
						Range: tokens[4].Span,
					},
				},
			},
			&ast.Literal{
				Kind:  token.String,
				Raw:   `"x,y"`,
				Range: tokens[7].Span,
			},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	if c.Peek().Kind != token.Comma {
		t.Fatalf("got %+v, want outer comma", c.Peek())
	}

	c.Advance()
	got, err = ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	wantField := &ast.Field{Parts: []string{"active"}, Range: tokens[10].Span}
	if !reflect.DeepEqual(got, wantField) {
		t.Fatalf("got %#v, want %#v", got, wantField)
	}

	if c.Peek().Kind != token.RightParen {
		t.Fatalf("got %+v, want outer right parenthesis", c.Peek())
	}
}

func TestParseNestedGroups(t *testing.T) {
	got, err := parseAll("((a+b))*c")
	if err != nil {
		t.Fatal(err)
	}

	root, ok := got.(*ast.Binary)
	if !ok || root.Operator.Kind != token.Star {
		t.Fatalf("got %#v, want multiplication", got)
	}

	outer, ok := root.Left.(*ast.Group)
	if !ok {
		t.Fatalf("got %T, want outer group", root.Left)
	}

	wantSpan := token.Span{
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
	}

	if outer.Span() != wantSpan {
		t.Errorf("got span %+v, want %+v", outer.Span(), wantSpan)
	}

	inner, ok := outer.Inner.(*ast.Group)
	if !ok {
		t.Fatalf("got %T, want inner group", outer.Inner)
	}

	addition, ok := inner.Inner.(*ast.Binary)
	if !ok || addition.Operator.Kind != token.Plus {
		t.Fatalf("got %#v, want addition", inner.Inner)
	}
}

func TestParsePrecedence(t *testing.T) {
	// The parser groups this as ((age + 5) > 30) && active. The outermost
	// operation is &&, so the comparison forms the left side of the tree.
	tokens, err := lexer.Lex("age + 5 > 30 && active")
	if err != nil {
		t.Fatal(err)
	}

	c, err := NewCursor(tokens)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseExpression(c)
	if err != nil {
		t.Fatal(err)
	}

	next := c.Peek()
	if next.Kind != token.EOF {
		t.Fatalf("unexpected trailing token: %+v", next)
	}

	want := &ast.Binary{
		Range: token.Span{
			Start: tokens[0].Span.Start,
			End:   tokens[6].Span.End,
		},
		Operator: tokens[5],
		Left: &ast.Binary{
			Range: token.Span{
				Start: tokens[0].Span.Start,
				End:   tokens[4].Span.End,
			},
			Operator: tokens[3],
			Left: &ast.Binary{
				Range: token.Span{
					Start: tokens[0].Span.Start,
					End:   tokens[2].Span.End,
				},
				Operator: tokens[1],
				Left: &ast.Field{
					Range: tokens[0].Span,
					Parts: []string{"age"},
				},
				Right: &ast.Literal{
					Range: tokens[2].Span,
					Kind:  token.Number,
					Raw:   "5",
				},
			},
			Right: &ast.Literal{
				Range: tokens[4].Span,
				Kind:  token.Number,
				Raw:   "30",
			},
		},
		Right: &ast.Field{
			Range: tokens[6].Span,
			Parts: []string{"active"},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func TestParseRecursionLimit(t *testing.T) {
	// The innermost x counts as one level. Wrapping it 255 times reaches the
	// limit of 256. Arguments side by side all share the same depth.
	tests := []struct {
		name    string
		source  string
		wantErr bool
	}{
		{
			name:   "255 prefixes",
			source: strings.Repeat("!", 255) + "x",
		},
		{
			name:    "256 prefixes",
			source:  strings.Repeat("!", 256) + "x",
			wantErr: true,
		},
		{
			name:   "255 groups",
			source: strings.Repeat("(", 255) + "x" + strings.Repeat(")", 255),
		},
		{
			name:    "256 groups",
			source:  strings.Repeat("(", 256) + "x" + strings.Repeat(")", 256),
			wantErr: true,
		},
		{
			name:   "255 nested calls",
			source: strings.Repeat("f(", 255) + "x" + strings.Repeat(")", 255),
		},
		{
			name:    "256 nested calls",
			source:  strings.Repeat("f(", 256) + "x" + strings.Repeat(")", 256),
			wantErr: true,
		},
		{
			name:   "300 sibling arguments",
			source: "f(" + strings.Repeat("x,", 299) + "x)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseAll(tt.source)
			if !tt.wantErr {
				if err != nil {
					t.Fatal(err)
				}

				if got == nil {
					t.Fatal("got nil expression")
				}
				return
			}

			parseErr, ok := errors.AsType[*Error](err)
			if !ok {
				t.Fatalf("got error %v, want *Error", err)
			}

			if parseErr.Message != "expression nesting limit exceeded" {
				t.Errorf("got message %q, want recursion limit error", parseErr.Message)
			}

			if got != nil {
				t.Fatalf("got partial tree: %#v", got)
			}
		})
	}
}

func TestParseTreeDepthLimit(t *testing.T) {
	// Each addition wraps the result so far, as in ((x + x) + x) + x. The
	// parser can build this in a loop, so the finished tree needs its own
	// depth check.
	tests := []struct {
		name    string
		terms   int
		wantErr bool
	}{
		{
			name:  "256 terms",
			terms: 256,
		},
		{
			name:    "257 terms",
			terms:   257,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := strings.Repeat("x+", tt.terms-1) + "x"
			got, err := parseAll(source)

			if !tt.wantErr {
				if err != nil {
					t.Fatal(err)
				}

				if got == nil {
					t.Fatal("got nil expression")
				}
				return
			}

			parseErr, ok := errors.AsType[*Error](err)
			if !ok {
				t.Fatalf("got error %v, want *Error", err)
			}

			if parseErr.Message != "expression tree depth limit exceeded" {
				t.Errorf("got message %q, want tree depth limit error", parseErr.Message)
			}

			if got != nil {
				t.Fatalf("got partial tree: %#v", got)
			}
		})
	}
}

func TestParseUnaryPrecedence(t *testing.T) {
	// A leading ! or - applies to the expression immediately after it. For
	// example, -a*b groups as (-a)*b.
	tests := []struct {
		source string
		want   string
	}{
		{
			source: "!a==b",
			want:   "((!a)==b)",
		},
		{
			source: "-a*b",
			want:   "((-a)*b)",
		},
		{
			source: "!!a",
			want:   "(!(!a))",
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			tokens, err := lexer.Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			c, err := NewCursor(tokens)
			if err != nil {
				t.Fatal(err)
			}

			got, err := ParseExpression(c)
			if err != nil {
				t.Fatal(err)
			}

			if c.Peek().Kind != token.EOF {
				t.Fatalf("unexpected trailing token: %+v", c.Peek())
			}

			gotShape := shape(t, got)
			if gotShape != tt.want {
				t.Errorf("got %s, want %s", gotShape, tt.want)
			}
		})
	}
}

func TestParseUnicodeOperatorPosition(t *testing.T) {
	got, err := parseAll(`"é" == name`)
	if err != nil {
		t.Fatal(err)
	}

	binary, ok := got.(*ast.Binary)
	if !ok {
		t.Fatalf("got %T, want *ast.Binary", got)
	}

	// The é takes two bytes but one column. With the quotes and space, four
	// characters occupy five bytes before the operator.
	want := token.Position{Offset: 5, Line: 1, Column: 5}
	if binary.Operator.Kind != token.EqualEqual || binary.Operator.Span.Start != want {
		t.Fatalf("unexpected operator: %+v", binary.Operator)
	}
}

// parseAll parses one complete standalone expression.
func parseAll(source string) (ast.Expr, error) {
	tokens, err := lexer.Lex(source)
	if err != nil {
		return nil, err
	}

	c, err := NewCursor(tokens)
	if err != nil {
		return nil, err
	}

	expr, err := ParseExpression(c)
	if err != nil {
		return nil, err
	}

	_, err = c.Expect(token.EOF, "expected end of expression")
	if err != nil {
		return nil, err
	}

	return expr, nil
}

// shape adds parentheses around operations so the tests can compare how
// expressions are grouped without checking every token position.
func shape(t testing.TB, expr ast.Expr) string {
	t.Helper()

	switch node := expr.(type) {
	case *ast.Binary:
		return "(" +
			shape(t, node.Left) +
			node.Operator.Lexeme +
			shape(t, node.Right) +
			")"

	case *ast.Field:
		return node.Parts[0]

	case *ast.Literal:
		return node.Raw

	case *ast.Unary:
		return "(" +
			node.Operator.Lexeme +
			shape(t, node.Operand) +
			")"

	default:
		t.Fatalf("unexpected node %T", expr)
		return ""
	}
}
