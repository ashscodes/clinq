package lexer

import (
	"fmt"

	"github.com/ashscodes/clinq/internal/token"
)

type Error struct {
	Message string
	Span    token.Span
}

func (e *Error) Error() string {
	return fmt.Sprintf(
		"%s at line %d, column %d",
		e.Message,
		e.Span.Start.Line,
		e.Span.Start.Column)
}

func Lex(source string) ([]token.Token, error) {
	s := scanner{
		pos: token.Position{
			Column: 1,
			Line:   1,
		},
		source: source,
	}

	tokens := make([]token.Token, 0)

	for {
		err := s.skipWhitespace()
		if err != nil {
			return nil, err
		}

		if s.pos.Offset == len(s.source) {
			tokens = append(tokens, token.Token{
				Kind: token.EOF,
				Span: token.Span{
					End:   s.pos,
					Start: s.pos,
				},
			})
			return tokens, nil
		}

		start := s.pos
		r, _, err := s.peek()
		if err != nil {
			return nil, err
		}

		var kind token.Kind

		switch {
		case isIdentifierStart(r):
			err := s.scanWhile(isIdentifierContinue)
			if err != nil {
				return nil, err
			}
			kind = identifierKind(source[start.Offset:s.pos.Offset])

		case isDigit(r):
			err := s.scanNumber()
			if err != nil {
				return nil, err
			}
			kind = token.Number

		case r == '(':
			_, err := s.advance()
			if err != nil {
				return nil, err
			}
			kind = token.LeftParen

		case r == ')':
			_, err := s.advance()
			if err != nil {
				return nil, err
			}
			kind = token.RightParen

		case r == '.':
			_, err := s.advance()
			if err != nil {
				return nil, err
			}
			kind = token.Dot

		case r == ',':
			_, err := s.advance()
			if err != nil {
				return nil, err
			}
			kind = token.Comma

		case r == '"':
			err := s.scanString()
			if err != nil {
				return nil, err
			}
			kind = token.String

		case isOperator(r):
			kind, err = s.scanOperator(start, r)
			if err != nil {
				return nil, err
			}

		default:
			_, err := s.advance()
			if err != nil {
				return nil, err
			}

			return nil, &Error{
				Message: fmt.Sprintf("unexpected character %q", r),
				Span: token.Span{
					Start: start,
					End:   s.pos,
				},
			}
		}

		end := s.pos
		tokens = append(tokens, token.Token{
			Kind:   kind,
			Lexeme: source[start.Offset:end.Offset],
			Span: token.Span{
				End:   end,
				Start: start,
			},
		})
	}
}

func hexDigitValue(r rune) (uint16, bool) {
	switch {
	case r >= '0' && r <= '9':
		return uint16(r - '0'), true
	case r >= 'a' && r <= 'f':
		return uint16(r - 'a' + 10), true
	case r >= 'A' && r <= 'F':
		return uint16(r - 'A' + 10), true
	default:
		return 0, false
	}
}

func identifierKind(name string) token.Kind {
	switch name {
	case "true":
		return token.True
	case "false":
		return token.False
	case "null":
		return token.Null
	default:
		return token.Identifier
	}
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func isIdentifierContinue(r rune) bool {
	return isIdentifierStart(r) || isDigit(r)
}

func isIdentifierStart(r rune) bool {
	return r == '_' ||
		r >= 'a' && r <= 'z' ||
		r >= 'A' && r <= 'Z'
}

func isOperator(r rune) bool {
	switch r {
	case '+', '-', '*', '/', '%', '=', '!', '<', '>', '&', '|':
		return true
	default:
		return false
	}
}
