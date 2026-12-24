package eval

import (
	"math"
	"testing"
)

func TestCompareOrdered(t *testing.T) {
	tests := []struct {
		name    string
		left    any
		right   any
		want    int
		wantErr bool
	}{
		{
			name:  "strings",
			left:  "Ada",
			right: "Bob",
			want:  -1,
		},
		{
			name:  "equal strings",
			left:  "Ada",
			right: "Ada",
		},
		{
			name:  "equal mixed numbers",
			left:  int64(2),
			right: float64(2),
		},
		{
			name:  "large integer first",
			left:  int64(9007199254740993),
			right: float64(9007199254740992),
			want:  1,
		},
		{
			name:  "large integer second",
			left:  float64(9007199254740992),
			right: int64(9007199254740993),
			want:  -1,
		},
		{
			name:    "string and number",
			left:    "2",
			right:   int64(2),
			wantErr: true,
		},
		{
			name:    "number and string",
			left:    int64(2),
			right:   "2",
			wantErr: true,
		},
		{
			name:    "null",
			left:    nil,
			right:   nil,
			wantErr: true,
		},
		{
			name:    "boolean",
			left:    true,
			right:   true,
			wantErr: true,
		},
		{
			name:    "NaN",
			left:    math.NaN(),
			right:   float64(1),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CompareOrdered(tt.left, tt.right)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestCompareValidated(t *testing.T) {
	// Sorting checks the keys before comparing them. Even here, the
	// comparison must distinguish large integers that would round to
	// the same float64.
	tests := []struct {
		left  any
		right any
		want  int
	}{
		{
			left:  "A",
			right: "a",
			want:  -1,
		},
		{
			left:  int64(2),
			right: float64(2),
			want:  0,
		},
		{
			left:  int64(9007199254740993),
			right: float64(9007199254740992),
			want:  1,
		},
		{
			left:  int64(math.MaxInt64),
			right: float64(1 << 63),
			want:  -1,
		},
		{
			left:  int64(math.MinInt64),
			right: -float64(1 << 63),
			want:  0,
		},
	}

	for _, tt := range tests {
		got := CompareValidated(tt.left, tt.right)
		if got != tt.want {
			t.Errorf(
				"compare(%v, %v) = %d, want %d",
				tt.left,
				tt.right,
				got,
				tt.want)
		}

		reverse := CompareValidated(tt.right, tt.left)
		if reverse != -tt.want {
			t.Errorf(
				"reverse compare(%v, %v) = %d, want %d",
				tt.right,
				tt.left,
				reverse,
				-tt.want)
		}
	}
}

func TestNegate(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		want    any
		wantErr bool
	}{
		{
			"integer",
			int64(5),
			int64(-5),
			false,
		},
		{
			"negative integer",
			int64(-5),
			int64(5),
			false,
		},
		{
			"float",
			1.5,
			-1.5,
			false,
		},
		{
			"minimum integer",
			int64(math.MinInt64),
			nil,
			true,
		},
		{
			"infinity",
			math.Inf(1),
			nil,
			true,
		},
		{
			"NaN",
			math.NaN(),
			nil,
			true,
		},
		{
			"boolean",
			true,
			nil,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Negate(tc.value)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}

func TestValidateOrdered(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		wantErr bool
	}{
		{
			name:  "integer",
			value: int64(2),
		},
		{
			name:  "float",
			value: float64(2),
		},
		{
			name:  "string",
			value: "Ada",
		},
		{
			name:    "null",
			wantErr: true,
		},
		{
			name:    "boolean",
			value:   true,
			wantErr: true,
		},
		{
			name:    "array",
			value:   []any{},
			wantErr: true,
		},
		{
			name:    "object",
			value:   map[string]any{},
			wantErr: true,
		},
		{
			name:    "NaN",
			value:   math.NaN(),
			wantErr: true,
		},
		{
			name:    "infinity",
			value:   math.Inf(1),
			wantErr: true,
		},
		{
			name:    "invalid UTF-8",
			value:   string([]byte{0xff}),
			wantErr: true,
		},
		{
			name:    "unsupported integer type",
			value:   int(2),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateOrdered(tt.value)
			if tt.wantErr && err == nil {
				t.Fatal("expected an error")
			}

			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateOrderKey(t *testing.T) {
	// A nil first value means we are checking the first record. Its
	// key sets the rule for the rest of the sort. Integers and floats
	// can be mixed, but a string such as "1" stays a string.
	tests := []struct {
		first any
		key   any
		valid bool
	}{
		{
			nil,
			nil,
			false,
		},
		{
			nil,
			"",
			true,
		},
		{
			nil,
			int64(0),
			true,
		},
		{
			"",
			int64(1),
			false,
		},
		{
			int64(0),
			"1",
			false,
		},
		{
			"a",
			"\xff",
			false,
		},
		{
			int64(0),
			math.Inf(1),
			false,
		},
		{
			float64(1),
			int64(2),
			true,
		},
		{
			int64(2),
			float64(1),
			true,
		},
	}

	for _, tt := range tests {
		err := ValidateOrderKey(tt.key, tt.first)
		if (err == nil) != tt.valid {
			t.Errorf(
				"first=%#v key=%#v: got %v, want valid=%t",
				tt.first,
				tt.key,
				err,
				tt.valid)
		}
	}
}
