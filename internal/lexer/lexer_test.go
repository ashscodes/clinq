package lexer

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ashscodes/clinq/internal/token"
)

func FuzzLexer(f *testing.F) {
	seeds := []string{
		"",
		"where(age>=18).take(2)",
		" \t\r\n",
		"1.5e-2",
		"1e+",
		`"é"`,
		`"\uD83D\uDE00"`,
		`"a\q"`,
		`"abc`,
		string([]byte{0xff}),
	}

	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, source string) {
		// Reading the same query twice should produce the same tokens
		// or the same error, even when the input contains invalid bytes.
		first, firstErr := Lex(source)
		second, secondErr := Lex(source)

		if (firstErr == nil) != (secondErr == nil) {
			t.Fatalf("inconsistent errors: %v and %v", firstErr, secondErr)
		}

		if firstErr != nil && firstErr.Error() != secondErr.Error() {
			t.Fatalf("inconsistent errors: %v and %v", firstErr, secondErr)
		}

		if !reflect.DeepEqual(first, second) {
			t.Fatalf("inconsistent tokens: %+v and %+v", first, second)
		}

		if firstErr != nil {
			if first != nil {
				t.Fatalf("error returned with tokens: %+v", first)
			}

			var lexErr *Error
			if !errors.As(firstErr, &lexErr) {
				t.Fatalf("got error %v, want *Error", firstErr)
			}

			start := lexErr.Span.Start
			end := lexErr.Span.End

			if start.Offset < 0 || end.Offset < start.Offset || end.Offset > len(source) {
				t.Fatalf("error has invalid span: %+v", lexErr.Span)
			}

			if start.Line < 1 || start.Column < 1 || end.Line < 1 || end.Column < 1 {
				t.Fatalf("error has invalid coordinates: %+v", lexErr.Span)
			}

			if end.Line < start.Line || (end.Line == start.Line && end.Column < start.Column) {
				t.Fatalf("error has reversed coordinates: %+v", lexErr.Span)
			}

			return
		}

		if len(first) == 0 {
			t.Fatal("successful lex returned no EOF")
		}

		// Whitespace can leave gaps between tokens, but their ranges
		// must never overlap. Each range must recover the original text.
		previousEnd := 0
		for i, tok := range first {
			start := tok.Span.Start.Offset
			end := tok.Span.End.Offset

			if start < previousEnd || end < start || end > len(source) {
				t.Fatalf("token %d has invalid span %+v", i, tok.Span)
			}

			if source[start:end] != tok.Lexeme {
				t.Fatalf("token %d lexeme %q does not match source", i, tok.Lexeme)
			}

			// EOF marks a position just past the last byte, so it is
			// the only token that covers no text.
			if tok.Kind == token.EOF {
				if i != len(first)-1 ||
					start != len(source) ||
					tok.Span.Start != tok.Span.End {
					t.Fatalf("invalid EOF token: %+v", tok)
				}
			} else if start == end {
				t.Fatalf("token %d has empty span: %+v", i, tok)
			}
			previousEnd = end
		}

		if first[len(first)-1].Kind != token.EOF {
			t.Fatal("missing final EOF")
		}
	})
}

func TestLexBasicBoundaries(t *testing.T) {
	// In a>b the lexer looks at b to check whether > starts a >=
	// operator. It must leave b available for the next token.
	tests := []struct {
		name       string
		source     string
		wantKinds  []token.Kind
		wantLexeme []string
	}{
		{
			name:       "greater leaves following token",
			source:     "a>b",
			wantKinds:  []token.Kind{token.Identifier, token.Greater, token.Identifier, token.EOF},
			wantLexeme: []string{"a", ">", "b", ""},
		},
		{
			name:       "identifier can start with underscore and contain digits",
			source:     "_field123",
			wantKinds:  []token.Kind{token.Identifier, token.EOF},
			wantLexeme: []string{"_field123", ""},
		},
		{
			name:   "comma punctuation",
			source: "address.city,active",
			wantKinds: []token.Kind{
				token.Identifier,
				token.Dot,
				token.Identifier,
				token.Comma,
				token.Identifier,
				token.EOF,
			},
			wantLexeme: []string{"address", ".", "city", ",", "active", ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			if len(got) != len(tt.wantKinds) {
				t.Fatalf("got %d tokens, want %d: %+v", len(got), len(tt.wantKinds), got)
			}

			for i, gotToken := range got {
				if gotToken.Kind != tt.wantKinds[i] || gotToken.Lexeme != tt.wantLexeme[i] {
					t.Errorf(
						"token %d = {%v %q}, want {%v %q}",
						i,
						gotToken.Kind,
						gotToken.Lexeme,
						tt.wantKinds[i],
						tt.wantLexeme[i])
				}
			}
		})
	}
}

func TestLexClassifiesKeywords(t *testing.T) {
	got, err := Lex("true false null trueValue falsey nullable _x2 True")
	if err != nil {
		t.Fatal(err)
	}

	wantKinds := []token.Kind{
		token.True,
		token.False,
		token.Null,
		token.Identifier,
		token.Identifier,
		token.Identifier,
		token.Identifier,
		token.Identifier,
		token.EOF,
	}

	wantLexemes := []string{
		"true",
		"false",
		"null",
		"trueValue",
		"falsey",
		"nullable",
		"_x2",
		"True",
		"",
	}

	if len(got) != len(wantKinds) {
		t.Fatalf("got %d tokens, want %d: %+v", len(got), len(wantKinds), got)
	}

	for i, gotToken := range got {
		if gotToken.Kind != wantKinds[i] || gotToken.Lexeme != wantLexemes[i] {
			t.Errorf(
				"token %d = {%v %q}, want {%v %q}",
				i,
				gotToken.Kind,
				gotToken.Lexeme,
				wantKinds[i],
				wantLexemes[i])
		}
	}
}

func TestLexErrorSpans(t *testing.T) {
	// The end offset points just past the problem. In "a = b",
	// the slice source[2:3] picks out only the invalid equals sign.
	tests := []struct {
		name   string
		source string
		span   token.Span
	}{
		{
			name:   "lone equals",
			source: "a = b",
			span: token.Span{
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
			},
		},
		{
			name:   "non-ASCII character",
			source: "é",
			span: token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 2,
					Line:   1,
					Column: 2,
				},
			},
		},
		{
			name:   "leading zero",
			source: "01",
			span: token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 2,
					Line:   1,
					Column: 3,
				},
			},
		},
		{
			name:   "number followed by letter",
			source: "2x",
			span: token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 2,
					Line:   1,
					Column: 3,
				},
			},
		},
		{
			name:   "number followed by underscore",
			source: "2_",
			span: token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 2,
					Line:   1,
					Column: 3,
				},
			},
		},
		{
			name:   "missing exponent digits",
			source: "1e+",
			span: token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 3,
					Line:   1,
					Column: 4,
				},
			},
		},
		{
			name:   "unknown escape",
			source: `"a\q"`,
			span: token.Span{
				Start: token.Position{
					Offset: 2,
					Line:   1,
					Column: 3,
				},
				End: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
			},
		},
		{
			name:   "unterminated string",
			source: `"abc`,
			span: token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
			},
		},
		{
			name:   "unpaired high surrogate",
			source: `"\uD800"`,
			span: token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 7,
					Line:   1,
					Column: 8,
				},
			},
		},
		{
			name:   "unpaired low surrogate",
			source: `"\uDC00"`,
			span: token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 7,
					Line:   1,
					Column: 8,
				},
			},
		},
		{
			name:   "unfinished escape",
			source: `"abc\`,
			span: token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 5,
					Line:   1,
					Column: 6,
				},
			},
		},
		{
			name:   "truncated unicode escape",
			source: `"\u12`,
			span: token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 5,
					Line:   1,
					Column: 6,
				},
			},
		},
		{
			name:   "raw newline in string",
			source: "\"a\nb\"",
			span: token.Span{
				Start: token.Position{
					Offset: 2,
					Line:   1,
					Column: 3,
				},
				End: token.Position{
					Offset: 3,
					Line:   2,
					Column: 1,
				},
			},
		},
		{
			name:   "high surrogate followed by non-low",
			source: `"\uD800\u0041"`,
			span: token.Span{
				Start: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
				End: token.Position{
					Offset: 7,
					Line:   1,
					Column: 8,
				},
			},
		},
		{
			name:   "invalid UTF-8",
			source: string([]byte{0xff}),
			span: token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
			},
		},
		{
			name:   "operator after Unicode string",
			source: `"é" =`,
			span: token.Span{
				Start: token.Position{
					Offset: 5,
					Line:   1,
					Column: 5,
				},
				End: token.Position{
					Offset: 6,
					Line:   1,
					Column: 6,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Lex(tt.source)

			var lexErr *Error
			if !errors.As(err, &lexErr) {
				t.Fatalf("got error %v, want *Error", err)
			}

			if lexErr.Span != tt.span {
				t.Errorf("got span %+v, want %+v", lexErr.Span, tt.span)
			}
		})
	}
}

func TestLexLineEndingPositions(t *testing.T) {
	// CR and LF each start a new line. Together, CRLF advances the
	// byte offset by two but starts only one new line. The tab before
	// d counts as one column regardless of how an editor displays it.
	const source = "a\nb\rc\r\n\td"

	want := []token.Token{
		{
			Kind:   token.Identifier,
			Lexeme: "a",
			Span: token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 1,
					Line:   1,
					Column: 2,
				},
			},
		},
		{
			Kind:   token.Identifier,
			Lexeme: "b",
			Span: token.Span{
				Start: token.Position{
					Offset: 2,
					Line:   2,
					Column: 1,
				},
				End: token.Position{
					Offset: 3,
					Line:   2,
					Column: 2,
				},
			},
		},
		{
			Kind:   token.Identifier,
			Lexeme: "c",
			Span: token.Span{
				Start: token.Position{
					Offset: 4,
					Line:   3,
					Column: 1,
				},
				End: token.Position{
					Offset: 5,
					Line:   3,
					Column: 2,
				},
			},
		},
		{
			Kind:   token.Identifier,
			Lexeme: "d",
			Span: token.Span{
				Start: token.Position{
					Offset: 8,
					Line:   4,
					Column: 2,
				},
				End: token.Position{
					Offset: 9,
					Line:   4,
					Column: 3,
				},
			},
		},
		{
			Kind:   token.EOF,
			Lexeme: "",
			Span: token.Span{
				Start: token.Position{
					Offset: 9,
					Line:   4,
					Column: 3,
				},
				End: token.Position{
					Offset: 9,
					Line:   4,
					Column: 3,
				},
			},
		},
	}

	got, err := Lex(source)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestLexMalformedSecondUnicodeEscape(t *testing.T) {
	// The first escape needs a partner. The invalid hex digit X is
	// in the second escape, so the error starts at its backslash.
	_, err := Lex(`"\uD83D\u12X4"`)

	var lexErr *Error
	if !errors.As(err, &lexErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	want := token.Position{
		Offset: 7,
		Line:   1,
		Column: 8,
	}

	if lexErr.Span.Start != want {
		t.Errorf("got start %+v, want %+v", lexErr.Span.Start, want)
	}
}

func TestLexNumberForms(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		wantKinds  []token.Kind
		wantLexeme []string
	}{
		{
			name:   "integer fraction and exponent",
			source: "0 12 1.5 1e3 1.5E-2",
			wantKinds: []token.Kind{
				token.Number,
				token.Number,
				token.Number,
				token.Number,
				token.Number,
				token.EOF,
			},
			wantLexeme: []string{"0", "12", "1.5", "1e3", "1.5E-2", ""},
		},
		{
			// A decimal point needs a digit on each side. The lexer
			// leaves the dot as a separate token in both examples.
			name:   "dot stays punctuation without fraction digits",
			source: ".5 1.",
			wantKinds: []token.Kind{
				token.Dot,
				token.Number,
				token.Number,
				token.Dot,
				token.EOF,
			},
			wantLexeme: []string{".", "5", "1", ".", ""},
		},
		{
			// The lexer checks how a number is written. The compiler
			// checks whether its value fits in the target type.
			name:       "large exponent",
			source:     "1e999",
			wantKinds:  []token.Kind{token.Number, token.EOF},
			wantLexeme: []string{"1e999", ""},
		},
		{
			// The leading minus is a separate token. The digits alone
			// exceed MaxInt64, but together they represent MinInt64.
			name:       "negative integer boundary",
			source:     "-9223372036854775808",
			wantKinds:  []token.Kind{token.Minus, token.Number, token.EOF},
			wantLexeme: []string{"-", "9223372036854775808", ""},
		},
		{
			name:       "positive exponent sign",
			source:     "1.2e+3",
			wantKinds:  []token.Kind{token.Number, token.EOF},
			wantLexeme: []string{"1.2e+3", ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			if len(got) != len(tt.wantKinds) {
				t.Fatalf("got %d tokens, want %d: %+v", len(got), len(tt.wantKinds), got)
			}

			for i, gotToken := range got {
				if gotToken.Kind != tt.wantKinds[i] || gotToken.Lexeme != tt.wantLexeme[i] {
					t.Errorf(
						"token %d = {%v %q}, want {%v %q}",
						i,
						gotToken.Kind,
						gotToken.Lexeme,
						tt.wantKinds[i],
						tt.wantLexeme[i])
				}
			}
		})
	}
}

func TestLexOperators(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		wantKinds  []token.Kind
		wantLexeme []string
	}{
		{
			name:   "multi-character",
			source: "a==b!=c<=d>=e&&f||g",
			wantKinds: []token.Kind{
				token.Identifier,
				token.EqualEqual,
				token.Identifier,
				token.NotEqual,
				token.Identifier,
				token.LessEqual,
				token.Identifier,
				token.GreaterEqual,
				token.Identifier,
				token.AndAnd,
				token.Identifier,
				token.OrOr,
				token.Identifier,
				token.EOF,
			},
			wantLexeme: []string{
				"a", "==", "b", "!=", "c", "<=", "d", ">=",
				"e", "&&", "f", "||", "g", "",
			},
		},
		{
			name:   "single-character",
			source: "+ - * / % ! < >",
			wantKinds: []token.Kind{
				token.Plus,
				token.Minus,
				token.Star,
				token.Slash,
				token.Percent,
				token.Not,
				token.Less,
				token.Greater,
				token.EOF,
			},
			wantLexeme: []string{"+", "-", "*", "/", "%", "!", "<", ">", ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			if len(got) != len(tt.wantKinds) {
				t.Fatalf("got %d tokens, want %d: %+v", len(got), len(tt.wantKinds), got)
			}

			for i, gotToken := range got {
				if gotToken.Kind != tt.wantKinds[i] || gotToken.Lexeme != tt.wantLexeme[i] {
					t.Errorf(
						"token %d = {%v %q}, want {%v %q}",
						i,
						gotToken.Kind,
						gotToken.Lexeme,
						tt.wantKinds[i],
						tt.wantLexeme[i])
				}
			}
		})
	}
}

func TestLexPipeline(t *testing.T) {
	const source = "where(age>=18).take(2)"
	pos := func(n int) token.Position {
		return token.Position{
			Column: n + 1,
			Line:   1,
			Offset: n,
		}
	}

	wantToken := func(kind token.Kind, start, end int) token.Token {
		return token.Token{
			Kind:   kind,
			Lexeme: source[start:end],
			Span: token.Span{
				End:   pos(end),
				Start: pos(start),
			},
		}
	}

	want := []token.Token{
		wantToken(token.Identifier, 0, 5),    // where
		wantToken(token.LeftParen, 5, 6),     // (
		wantToken(token.Identifier, 6, 9),    // age
		wantToken(token.GreaterEqual, 9, 11), // >=
		wantToken(token.Number, 11, 13),      // 18
		wantToken(token.RightParen, 13, 14),  // )
		wantToken(token.Dot, 14, 15),         // .
		wantToken(token.Identifier, 15, 19),  // take
		wantToken(token.LeftParen, 19, 20),   // (
		wantToken(token.Number, 20, 21),      // 2
		wantToken(token.RightParen, 21, 22),  // )
		wantToken(token.EOF, 22, 22),         // end of input
	}

	got, err := Lex(source)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestLexRejectsInvalidStringEscapes(t *testing.T) {
	sources := []string{
		`"\q"`,
		`"abc\`,
	}

	for _, source := range sources {
		t.Run(source, func(t *testing.T) {
			_, err := Lex(source)
			if err == nil {
				t.Fatal("Lex() returned nil error, want an error")
			}
		})
	}
}

func TestLexRejectsMalformedNumbers(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		wantMessage string
	}{
		{
			name:        "leading zero",
			source:      "01",
			wantMessage: "leading zero in number",
		},
		{
			name:        "number followed by letter",
			source:      "2x",
			wantMessage: "invalid character after number",
		},
		{
			name:        "number followed by underscore",
			source:      "2_",
			wantMessage: "invalid character after number",
		},
		{
			name:        "exponent without digits",
			source:      "1e+",
			wantMessage: "exponent requires a digit",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Lex(tt.source)
			if err == nil {
				t.Fatal("Lex() returned nil error, want an error")
			}

			if !strings.Contains(err.Error(), tt.wantMessage) {
				t.Fatalf("error = %q, want it to contain %q", err, tt.wantMessage)
			}
		})
	}
}

func TestLexRejectsMalformedStrings(t *testing.T) {
	sources := []string{
		`"abc`,
		"\"a\nb\"",
		"\"a\tb\"",
	}

	for _, source := range sources {
		t.Run(source, func(t *testing.T) {
			_, err := Lex(source)
			if err == nil {
				t.Fatal("Lex() returned nil error, want an error")
			}
		})
	}
}

func TestLexReportsInvalidInput(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		wantErr string
	}{
		{
			name:    "unsupported character",
			source:  "a = b",
			wantErr: "unexpected character '=' at line 1, column 3",
		},
		{
			name:    "unsupported character at start",
			source:  "@",
			wantErr: "unexpected character '@' at line 1, column 1",
		},
		{
			name:    "non-ASCII identifier character",
			source:  "aé",
			wantErr: "unexpected character 'é' at line 1, column 2",
		},
		{
			name:    "invalid UTF-8",
			source:  string([]byte{0xff}),
			wantErr: "invalid UTF-8 at line 1, column 1",
		},
		{
			name:    "lone equals at EOF",
			source:  "=",
			wantErr: "unexpected character '=' at line 1, column 1",
		},
		{
			name:    "lone ampersand at EOF",
			source:  "&",
			wantErr: "unexpected character '&' at line 1, column 1",
		},
		{
			name:    "lone pipe at EOF",
			source:  "|",
			wantErr: "unexpected character '|' at line 1, column 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Lex(tt.source)
			if err == nil {
				t.Fatal("Lex() returned nil error, want an error")
			}

			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLexSimpleStringEscapes(t *testing.T) {
	const source = `"\"\\\/\b\f\n\r\t"`

	got, err := Lex(source)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 {
		t.Fatalf("got %d tokens, want String and EOF: %+v", len(got), got)
	}

	if got[0].Kind != token.String || got[0].Lexeme != source {
		t.Errorf("got string token %+v, want lexeme %q", got[0], source)
	}

	if got[1].Kind != token.EOF {
		t.Errorf("got final token %+v, want EOF", got[1])
	}
}

func TestLexStringContainsPunctuation(t *testing.T) {
	const source = `contains(name,"x,y.z")`

	got, err := Lex(source)
	if err != nil {
		t.Fatal(err)
	}

	wantKinds := []token.Kind{
		token.Identifier,
		token.LeftParen,
		token.Identifier,
		token.Comma,
		token.String,
		token.RightParen,
		token.EOF,
	}

	wantLexemes := []string{"contains", "(", "name", ",", `"x,y.z"`, ")", ""}

	if len(got) != len(wantKinds) {
		t.Fatalf("got %d tokens, want %d: %+v", len(got), len(wantKinds), got)
	}

	for i, gotToken := range got {
		if gotToken.Kind != wantKinds[i] || gotToken.Lexeme != wantLexemes[i] {
			t.Errorf("token %d = {%v %q}, want {%v %q}",
				i,
				gotToken.Kind,
				gotToken.Lexeme,
				wantKinds[i],
				wantLexemes[i])
		}
	}
}

func TestLexStringPositions(t *testing.T) {
	const source = "\"é\"\r\n\tx"

	want := []token.Token{
		{
			Kind:   token.String,
			Lexeme: "\"é\"",
			Span: token.Span{
				Start: token.Position{
					Offset: 0,
					Line:   1,
					Column: 1,
				},
				End: token.Position{
					Offset: 4,
					Line:   1,
					Column: 4,
				},
			},
		},
		{
			Kind:   token.Identifier,
			Lexeme: "x",
			Span: token.Span{
				Start: token.Position{
					Offset: 7,
					Line:   2,
					Column: 2,
				},
				End: token.Position{
					Offset: 8,
					Line:   2,
					Column: 3,
				},
			},
		},
		{
			Kind: token.EOF,
			Span: token.Span{
				Start: token.Position{
					Offset: 8,
					Line:   2,
					Column: 3,
				},
				End: token.Position{
					Offset: 8,
					Line:   2,
					Column: 3,
				},
			},
		},
	}

	got, err := Lex(source)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestLexUnicodeEscapes(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		wantErr bool
	}{
		{
			name:   "basic escape",
			source: `"\u00e9"`,
		},
		{
			// These two escapes represent one character (😀). The high
			// surrogate must come first, followed by the low surrogate.
			name:   "surrogate pair",
			source: `"\uD83D\uDE00"`,
		},
		{
			name:    "truncated escape",
			source:  `"\u123"`,
			wantErr: true,
		},
		{
			name:    "invalid hex",
			source:  `"\u12x4"`,
			wantErr: true,
		},
		{
			name:    "isolated high surrogate",
			source:  `"\uD800"`,
			wantErr: true,
		},
		{
			name:    "isolated low surrogate",
			source:  `"\uDC00"`,
			wantErr: true,
		},
		{
			name:    "high followed by non-low",
			source:  `"\uD800\u0041"`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Lex(tt.source)
			if tt.wantErr {
				if err == nil {
					t.Fatal("Lex() returned nil error, want an error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if len(got) != 2 {
				t.Fatalf("got %d tokens, want String and EOF: %+v", len(got), got)
			}

			if got[0].Kind != token.String || got[0].Lexeme != tt.source {
				t.Errorf("got string token %+v, want lexeme %q", got[0], tt.source)
			}

			if got[1].Kind != token.EOF {
				t.Errorf("got final token %+v, want EOF", got[1])
			}
		})
	}
}

func TestLexUnicodeStringPositions(t *testing.T) {
	// Each string has two quotes and one rune between them, so both
	// end at column 4. The replacement character takes three bytes
	// in UTF-8 and the emoji takes four, giving different byte offsets.
	tests := []struct {
		name      string
		source    string
		endOffset int
	}{
		{name: "replacement character", source: `"�"`, endOffset: 5},
		{name: "emoji", source: `"😀"`, endOffset: 6},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			end := token.Position{
				Offset: tt.endOffset,
				Line:   1,
				Column: 4,
			}

			want := []token.Token{
				{
					Kind:   token.String,
					Lexeme: tt.source,
					Span: token.Span{
						Start: token.Position{
							Offset: 0,
							Line:   1,
							Column: 1,
						},
						End: end,
					},
				},
				{
					Kind: token.EOF,
					Span: token.Span{
						Start: end,
						End:   end,
					},
				},
			}

			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestLexWhitespaceOnly(t *testing.T) {
	tests := []struct {
		name   string
		source string
		end    token.Position
	}{
		{
			name:   "empty",
			source: "",
			end:    token.Position{Line: 1, Column: 1},
		},
		{
			name:   "spaces only",
			source: "   ",
			end:    token.Position{Offset: 3, Line: 1, Column: 4},
		},
		{
			name:   "mixed trailing whitespace",
			source: " \t\r\n",
			end:    token.Position{Offset: 4, Line: 2, Column: 1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Lex(tt.source)
			if err != nil {
				t.Fatal(err)
			}

			want := []token.Token{{
				Kind: token.EOF,
				Span: token.Span{
					Start: tt.end,
					End:   tt.end,
				},
			}}

			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}
