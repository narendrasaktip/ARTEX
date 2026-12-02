package server

import (
	"strings"
	"testing"
)

func TestGoalGateCheck(t *testing.T) {
	good := map[string]string{
		"url target":         "Audit " + strings.Repeat("x ", 60) + " at https://example.com/app every module for injection issues and record one finding per issue with evidence.",
		"bare domain":        strings.Repeat("probe ", 25) + "the api at target.example.org for unauthenticated data exposure, one record proof, then stop.",
		"ipv4":               strings.Repeat("recon ", 25) + "10.0.0.5 and map every listening service before any test.",
		"localhost port":     strings.Repeat("verify ", 25) + "localhost:3000 health endpoints respond identically before and after config reload.",
		"path":               strings.Repeat("review ", 25) + "the module at /app/data/core for hardcoded secrets and report each hit.",
		"targetless opt-out": "[targetless] " + strings.Repeat("summarize ", 20) + "the attached material into a prioritized hypothesis list.",
	}
	good["targetless short but marked"] = "[targetless] analyze nothing"

	bad := map[string]string{
		"no target long": strings.Repeat("do a thorough security review of everything and report anything interesting that comes up during the exploration phase of this audit, thanks. ", 2),
		"too short":      "audit the site",
		"short and bare": "find bugs",
	}
	for name, g := range good {
		if name == "targetless short+:url" {
			continue
		}
		if err := goalGateCheck(g); err != nil {
			t.Errorf("%s: unexpected error: %v", name, err)
		}
	}
	for name, g := range bad {
		if err := goalGateCheck(g); err == nil {
			t.Errorf("%s: expected error, got none", name)
		}
	}
}

func TestGoalScopeTargets(t *testing.T) {
	cases := []struct {
		name string
		goal string
		want []goalScopeTarget
	}{
		{
			name: "url becomes subdomain",
			goal: "Audit https://sepatu.cicuci.com/api/v1/health for auth bypass and record evidence.",
			want: []goalScopeTarget{{Kind: "root_domain", Value: "cicuci.com"}},
		},
		{
			name: "url and bare domain dedupe",
			goal: "Probe https://api.example.org/v1 and also api.example.org directly.",
			want: []goalScopeTarget{{Kind: "root_domain", Value: "example.org"}},
		},
		{
			name: "ipv4 with port becomes ip",
			goal: "Recon 10.0.0.5:8080 and map every listening service.",
			want: []goalScopeTarget{{Kind: "ip", Value: "10.0.0.5"}},
		},
		{
			name: "localhost skipped",
			goal: "Verify localhost:3000 health endpoints respond identically.",
			want: nil,
		},
		{
			name: "targetless opt-out",
			goal: "[targetless] summarize the attached material into hypotheses.",
			want: nil,
		},
		{
			name: "trailing dot and case normalized",
			goal: "Check HTTPS://Sepatu.Cicuci.COM./login for redirect issues.",
			want: []goalScopeTarget{{Kind: "root_domain", Value: "cicuci.com"}},
		},
		{
			name: "partial suffix host dropped",
			goal: "Audit https://sepatu.cicuci.com/api/v1/health for auth bypass.",
			want: []goalScopeTarget{{Kind: "root_domain", Value: "cicuci.com"}},
		},
		{
			name: "deep subdomain approves the registrable root",
			goal: "Audit https://a.b.example.co.uk/x for injection.",
			want: []goalScopeTarget{{Kind: "root_domain", Value: "example.co.uk"}},
		},
		{
			name: "shared suffix host stays its own root",
			goal: "Audit https://user.github.io/x for injection.",
			want: []goalScopeTarget{{Kind: "root_domain", Value: "user.github.io"}},
		},
		{
			name: "two distinct hosts both kept",
			goal: "Compare https://a.example.com/x with https://b.example.org/y.",
			want: []goalScopeTarget{
				{Kind: "root_domain", Value: "example.com"},
				{Kind: "root_domain", Value: "example.org"},
			},
		},
	}
	for _, tc := range cases {
		got := goalScopeTargets(tc.goal)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
			}
		}
	}
}

func TestGoalScopeTargetsCap(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 15; i++ {
		b.WriteString("host")
		b.WriteString(string(rune('a' + i)))
		b.WriteString(".example.com ")
	}
	if got := goalScopeTargets(b.String()); len(got) != maxGoalScopeTargets {
		t.Fatalf("got %d targets, want cap %d", len(got), maxGoalScopeTargets)
	}
}
