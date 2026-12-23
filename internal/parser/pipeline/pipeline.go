// Package pipeline parses a clinq query into an ordered sequence of stages and
// their arguments.
package pipeline

import (
	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/parser"
	"github.com/ashscodes/clinq/internal/parser/expression"
	"github.com/ashscodes/clinq/internal/token"
)

// Parse reads a complete query from a sequence of tokens and returns its
// pipeline syntax tree.
//
// Each stage consists of a name and a parenthesised list of arguments. Stages
// are separated by dots, and each argument is parsed as an expression.
//
// The compiler determines whether a stage is supported and whether its
// arguments are valid for that stage.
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
				// The expression parser leaves the next comma or closing
				// parenthesis for the pipeline parser to consume.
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
