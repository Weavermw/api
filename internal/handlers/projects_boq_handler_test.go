package handlers

import "testing"

func TestCanonicalBoqKey(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{
			name: "compact uuid",
			raw:  "546de0af6c7ee8a49f5c361df29a3081",
			want: "546de0af-6c7e-e8a4-9f5c-361df29a3081",
			ok:   true,
		},
		{
			name: "canonical uuid",
			raw:  "546de0af-6c7e-e8a4-9f5c-361df29a3081",
			want: "546de0af-6c7e-e8a4-9f5c-361df29a3081",
			ok:   true,
		},
		{
			name: "invalid key",
			raw:  "not-a-uuid",
			ok:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := canonicalBoqKey(test.raw)
			if ok != test.ok {
				t.Fatalf("canonicalBoqKey(%q) ok = %t, want %t", test.raw, ok, test.ok)
			}
			if got != test.want {
				t.Errorf("canonicalBoqKey(%q) = %q, want %q", test.raw, got, test.want)
			}
		})
	}
}
