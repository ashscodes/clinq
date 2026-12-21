package pipeline

import (
	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/parser"
	"github.com/ashscodes/clinq/internal/parser/expression"
	"github.com/ashscodes/clinq/internal/token"
)

// Parse parses a complete stage chain using one cursor.
func Parse(tokens []token.Token) (*ast.Pipeline, error) {
	cursor, err := parser.NewCursor(tokens)
	if err != nil {
		return nil, err
	}

	var stages []ast.Stage

	for {
		name, err := cursor.Expect(token.Identifier, "expected stage name")
		if err != nil {
			return nil, err
		}

		_, err = cursor.Expect(token.LeftParen, "expected opening parenthesis")
		if err != nil {
			return nil, err
		}

		var args []ast.Expr
		if cursor.Peek().Kind != token.RightParen {
			for {
				arg, err := expression.Parse(cursor)
				if err != nil {
					return nil, err
				}

				args = append(args, arg)
				if !cursor.Match(token.Comma) {
					break
				}
			}
		}

		close, err := cursor.Expect(token.RightParen, "expected closing parenthesis")
		if err != nil {
			return nil, err
		}

		stages = append(stages, ast.Stage{
			Args: args,
			Name: name,
			Range: token.Span{
				Start: name.Span.Start,
				End:   close.Span.End,
			},
		})

		if cursor.Peek().Kind == token.EOF {
			return &ast.Pipeline{
				Range: token.Span{
					Start: stages[0].Range.Start,
					End:   stages[len(stages)-1].Range.End,
				},
				Stages: stages,
			}, nil
		}

		_, err = cursor.Expect(token.Dot, "expected stage separator")
		if err != nil {
			return nil, err
		}
	}
}
