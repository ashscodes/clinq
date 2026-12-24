package eval

import (
	"math"
	"reflect"
	"testing"

	"github.com/ashscodes/clinq/internal/core"
)

func TestLookupErrorPaths(t *testing.T) {
	// Report both the full path and where the lookup stopped. For
	// address.city.name, the problem may be the value of address.city.
	tests := []struct {
		name  string
		item  core.Item
		parts []string
		want  string
	}{
		{
			"null intermediate",
			core.Item{
				"address": nil,
			},
			[]string{"address", "city"},
			"address.city: expected address to be an object, got null",
		},
		{
			"scalar intermediate",
			core.Item{
				"address": int64(42),
			},
			[]string{"address", "city"},
			"address.city: expected address to be an object, got int64",
		},
		{
			"deeper intermediate",
			core.Item{
				"address": map[string]any{
					"city": true,
				},
			},
			[]string{"address", "city", "name"},
			"address.city.name: expected address.city to be an object, got bool",
		},
		{
			"missing leaf",
			core.Item{
				"address": map[string]any{},
			},
			[]string{"address", "city"},
			`address.city: field "city" not found`,
		},
		{
			"missing first segment",
			core.Item{},
			[]string{"address", "city"},
			`address.city: field "address" not found`,
		},
		{
			"array intermediate",
			core.Item{
				"address": []any{},
			},
			[]string{"address", "city"},
			"address.city: expected address to be an object, got array",
		},
		{
			"nil object intermediate",
			core.Item{
				"address": map[string]any(nil),
			},
			[]string{"address", "city"},
			"address.city: expected address to be an object, got nil object",
		},
		{
			"missing single field",
			core.Item{},
			[]string{"name"},
			`field "name" not found`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Lookup(tc.item, tc.parts)
			if err == nil {
				t.Fatal("expected an error")
			}

			if err.Error() != tc.want {
				t.Errorf("got %q, want %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLookupPaths(t *testing.T) {
	// A city field can hold null. If city is missing, or address itself
	// is null, the lookup cannot reach that field and must fail.
	tests := []struct {
		name    string
		item    core.Item
		parts   []string
		want    any
		wantErr bool
	}{
		{
			"nested null",
			core.Item{
				"address": map[string]any{
					"city": nil,
				},
			},
			[]string{"address", "city"},
			nil,
			false,
		},
		{
			"missing nested field",
			core.Item{
				"address": map[string]any{},
			},
			[]string{"address", "city"},
			nil,
			true,
		},
		{
			"null intermediate",
			core.Item{
				"address": nil,
			},
			[]string{"address", "city"},
			nil,
			true,
		},
		{
			"case sensitive",
			core.Item{
				"Address": map[string]any{
					"city": "Paris",
				},
			},
			[]string{"address", "city"},
			nil,
			true,
		},
		{
			"unread sibling",
			core.Item{
				"value":  int64(1),
				"unread": int(2),
			},
			[]string{"value"},
			int64(1),
			false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Lookup(tc.item, tc.parts)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestLookupValueValidation(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		wantErr bool
	}{
		{
			"null",
			nil,
			false,
		},
		{
			"boolean",
			true,
			false,
		},
		{
			"integer",
			int64(5),
			false,
		},
		{
			"float",
			1.5,
			false,
		},
		{
			"string",
			"hello",
			false,
		},
		{
			"object",
			map[string]any{"x": int64(1)},
			false,
		},
		{
			"array",
			[]any{int64(1)},
			false,
		},
		{
			"Go int",
			5,
			true,
		},
		{
			"invalid UTF-8",
			string([]byte{0xff}),
			true,
		},
		{
			"NaN",
			math.NaN(),
			true,
		},
		{
			"infinity",
			math.Inf(1),
			true,
		},
		{
			"nil object",
			map[string]any(nil),
			true,
		},
		{
			"nil array",
			[]any(nil),
			true,
		},
		{
			"typed nil",
			(*int)(nil),
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			item := core.Item{"value": tc.value}
			got, err := Lookup(item, []string{"value"})

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected a validation error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, tc.value) {
				t.Errorf("got %#v, want %#v", got, tc.value)
			}
		})
	}
}
