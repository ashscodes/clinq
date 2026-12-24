package parser

import (
	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/token"
)

// ParsePipeline reads a complete sequence of tokens and returns an
// [ast.Pipeline].
//
// Each stage consists of a name followed by parentheses containing zero or more
// arguments. Dots separate consecutive stages.
//
// For example, the query:
//
//	where(age >= 18).select(name)
//
// contains two stages. The first has a comparison expression as its argument,
// and the second has a field expression.
//
// [ParseExpression] handles the arguments within each stage. The compiler
// checks whether the stages are supported and their arguments are valid.
func ParsePipeline(tokens []token.Token) (*ast.Pipeline, error) {
	cursor, err := NewCursor(tokens)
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

		// Some stages, such as count(), have no arguments. An immediate closing
		// parenthesis completes the argument list.
		if cursor.Peek().Kind != token.RightParen {
			for {
				// The expression parser leaves the next comma or closing
				// parenthesis for the pipeline parser to consume.
				arg, err := ParseExpression(cursor)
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

		// The pipeline spans from the first stage name to the closing
		// parenthesis of the final stage, excluding surrounding whitespace.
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
