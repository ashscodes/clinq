// Package lexer breaks a clinq query into individual tokens.
//
// For example, the expression age >= 18 produces three tokens: an identifier, a
// comparison operator and a number.
//
// Each token retains its original text and position in the query so that errors
// can be reported at the correct location.
//
// The lexer identifies the individual parts of a query. The parser determines
// how those parts fit together.
package lexer

import (
	"fmt"

	"github.com/ashscodes/clinq/internal/token"
)

// Error describes a problem encountered while reading a query and
// identifies the text that caused it.
type Error struct {
	Message string     // Description of the problem.
	Span    token.Span // Location of the problem in the original query.
}

// Error returns the error message with its line and column number.
func (e *Error) Error() string {
	return fmt.Sprintf(
		"%s at line %d, column %d",
		e.Message,
		e.Span.Start.Line,
		e.Span.Start.Column)
}

// Lex breaks a query into a sequence of [token.Token] values.
//
// Whitespace between tokens is ignored. For example, age>=18 and age >= 18
// produce the same sequence of token kinds and values.
//
// Each token retains its original text and location in the query.
//
// A successful result always ends with [token.EOF], even when the query is
// empty. If invalid input is encountered, Lex returns the first [Error] and no
// tokens.
func Lex(source string) ([]token.Token, error) {
	// Line and column numbers start at one for error messages.  The byte offset
	// starts at zero so it can be used to index the original query.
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

		// An explicit end-of-input token allows the parser to recognise when it
		// has reached the end of the query.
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

		// Remember where the token begins. Once it has been read, the start and
		// end positions identify its original text.
		start := s.pos
		r, _, err := s.peek()
		if err != nil {
			return nil, err
		}

		var kind token.Kind

		switch {
		case isIdentifierStart(r):
			// Read the complete name before checking for a keyword. For
			// example, trueValue is an identifier rather than the keyword true
			// followed by Value.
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

		// Use the original query text so that numbers, quoted strings and
		// escape sequences retain their exact spelling.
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

// hexDigitValue returns the numeric value of a hexadecimal digit and reports
// whether the character is valid.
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

// identifierKind recognises the keywords true, false and null. All other names
// are treated as identifiers, including field names, function names and query
// stages.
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

// isDigit reports whether a character is a decimal digit.
func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

// isIdentifierContinue reports whether a character can appear after the first
// character of an identifier.
//
// Digits are allowed after the first character, so user2 is a valid identifier.
func isIdentifierContinue(r rune) bool {
	return isIdentifierStart(r) || isDigit(r)
}

// isIdentifierStart reports whether a character can begin an identifier.
// Identifiers must start with an ASCII letter or an underscore.
func isIdentifierStart(r rune) bool {
	return r == '_' ||
		r >= 'a' && r <= 'z' ||
		r >= 'A' && r <= 'Z'
}

// isOperator reports whether a character can begin an operator.
//
// Some characters are valid operators on their own, while others require a
// second character, such as && and ||.
func isOperator(r rune) bool {
	switch r {
	case '+', '-', '*', '/', '%', '=', '!', '<', '>', '&', '|':
		return true
	default:
		return false
	}
}
