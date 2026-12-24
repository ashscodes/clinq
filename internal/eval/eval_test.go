package eval

import "testing"

func TestStringContains(t *testing.T) {
	tests := []struct {
		name    string
		text    any
		part    any
		want    bool
		wantErr bool
	}{
		{
			"match",
			"bluebird",
			"blue",
			true,
			false,
		},
		{
			"case sensitive",
			"Bluebird",
			"blue",
			false,
			false,
		},
		{
			"empty part",
			"bluebird",
			"",
			true,
			false,
		},
		{
			"invalid text",
			nil,
			"x",
			false,
			true,
		},
		{
			"invalid part",
			"text",
			int64(1),
			false,
			true,
		},
		{
			"invalid UTF-8",
			"text",
			string([]byte{0xff}),
			false,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := StringContains(tc.text, tc.part)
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
				t.Errorf("got %v (%T), want %v", got, got, tc.want)
			}
		})
	}
}

func TestStringLength(t *testing.T) {
	// A single é counts as one code point. An e followed by a separate
	// accent can look identical but counts as two. The emoji counts as
	// one even though it takes four bytes in UTF-8.
	tests := []struct {
		name    string
		value   any
		want    int64
		wantErr bool
	}{
		{
			"empty",
			"",
			0,
			false,
		},
		{
			"ASCII",
			"hello",
			5,
			false,
		},
		{
			"accented",
			"caf\u00e9",
			4,
			false,
		},
		{
			"combining mark",
			"e\u0301",
			2,
			false,
		},
		{
			"emoji",
			"\U0001F600",
			1,
			false,
		},
		{
			"null",
			nil,
			0,
			true,
		},
		{
			"number",
			int64(1),
			0,
			true,
		},
		{
			"invalid UTF-8",
			string([]byte{0xff}),
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := StringLength(tc.value)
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
				t.Errorf("got %v (%T), want int64(%d)", got, got, tc.want)
			}
		})
	}
}

func TestStringLower(t *testing.T) {
	tests := []struct {
		value   any
		want    string
		wantErr bool
	}{
		{
			"Bob",
			"bob",
			false,
		},
		{
			"\u00c9COLE",
			"\u00e9cole",
			false,
		},
		{
			nil,
			"",
			true,
		},
		{
			string([]byte{0xff}),
			"",
			true,
		},
	}

	for _, tc := range tests {
		got, err := StringLower(tc.value)
		if tc.wantErr {
			if err == nil {
				t.Errorf("value %v: expected an error", tc.value)
			}
			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		if got != tc.want {
			t.Errorf("got %v (%T), want %q", got, got, tc.want)
		}
	}
}
