package compiler

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/token"
)

// compileLiteral decodes a literal once during compilation.
func compileLiteral(literal *ast.Literal) (core.EvalFunc, error) {
	var value any
	switch literal.Kind {
	case token.Number:
		if strings.ContainsAny(literal.Raw, ".eE") {
			number, err := strconv.ParseFloat(literal.Raw, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid float literal %q: %w", literal.Raw, err)
			}

			if math.IsInf(number, 0) || math.IsNaN(number) {
				return nil, fmt.Errorf("float literal %q must be finite", literal.Raw)
			}
			value = number
		} else {
			number, err := strconv.ParseInt(literal.Raw, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid integer literal %q: %w", literal.Raw, err)
			}
			value = number
		}

	case token.String:
		var text string
		err := json.Unmarshal([]byte(literal.Raw), &text)
		if err != nil {
			return nil, fmt.Errorf("invalid string literal %q: %w", literal.Raw, err)
		}
		value = text

	case token.True:
		value = true

	case token.False:
		value = false

	case token.Null:
		value = nil

	default:
		return nil, fmt.Errorf("unsupported literal kind %v", literal.Kind)
	}

	return func(_ core.Item) (any, error) {
		return value, nil
	}, nil
}
