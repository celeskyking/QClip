package id

import "testing"

func TestNewIsValidUUIDv7(t *testing.T) {
	s := New()
	if len(s) != 36 {
		t.Fatalf("length = %d, want 36 (%q)", len(s), s)
	}
	if s[14] != '7' {
		t.Fatalf("version nibble = %c, want 7 (%q)", s[14], s)
	}
	if v := s[19]; v != '8' && v != '9' && v != 'a' && v != 'b' {
		t.Fatalf("variant nibble = %c, want 8/9/a/b (%q)", v, s)
	}
}

func TestValid(t *testing.T) {
	if !Valid(New()) {
		t.Fatal("fresh id should be valid")
	}
	for _, bad := range []string{"", "abc", "not-a-uuid-at-all-really-nope-12345", "0190b1c2-0000-7000-8000-00000000000z"} {
		if Valid(bad) {
			t.Fatalf("%q should be invalid", bad)
		}
	}
}

func TestNewIsUnique(t *testing.T) {
	seen := make(map[string]struct{}, 1000)
	for i := 0; i < 1000; i++ {
		v := New()
		if _, dup := seen[v]; dup {
			t.Fatalf("duplicate id %s", v)
		}
		seen[v] = struct{}{}
	}
}
