package users

import (
	"strings"
	"testing"
)

func TestNormalizeHandle(t *testing.T) {
	tests := []struct{ in, want string }{
		{"MapleInk", "mapleink"},
		{"maple.ink", "maple_ink"},
		{"  Maple  Ink ", "maple_ink"},
		{"--maple--ink--", "maple_ink"},
		{"Zoë Chen", "zo_chen"},
		{"日本", ""},
		{"a", "a"},
		{strings.Repeat("ab", 20), strings.Repeat("ab", 15)},
		{strings.Repeat("a", 29) + "_b", strings.Repeat("a", 29)},
	}
	for _, tt := range tests {
		if got := NormalizeHandle(tt.in); got != tt.want {
			t.Errorf("NormalizeHandle(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestValidHandle(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"abc", true},
		{"ab", false},
		{"_abc", false},
		{"abc_", true},
		{"ABC", false},
		{"a-b-c", false},
		{strings.Repeat("a", 30), true},
		{strings.Repeat("a", 31), false},
	}
	for _, tt := range tests {
		if got := ValidHandle(tt.in); got != tt.want {
			t.Errorf("ValidHandle(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
