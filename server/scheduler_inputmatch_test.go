package server

import "testing"

func TestInputMatches(t *testing.T) {
	cases := []struct {
		set   []string
		input string
		want  bool
	}{
		{nil, "anything", true},                                  // empty set = every call fires
		{[]string{}, "anything", true},                           //
		{[]string{"cve-"}, `{"summary":"CVE-2021-44228"}`, true}, // case-insensitive
		{[]string{"banner"}, `{"summary":"no match here"}`, false},
		{[]string{"", "version"}, `{"summary":"Apache version 2.4.49"}`, true}, // blank entry ignored
		{[]string{""}, "x", false},                                             // only blanks = no match
	}
	for _, c := range cases {
		if got := inputMatches(c.set, c.input); got != c.want {
			t.Errorf("inputMatches(%q, %q) = %v, want %v", c.set, c.input, got, c.want)
		}
	}
}
