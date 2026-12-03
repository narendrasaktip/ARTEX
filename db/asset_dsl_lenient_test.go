package db

import "testing"

// TestParseDSLLenient covers the shapes the worker agent actually emits: SQL-ish
// LIKE, quoted values, and a bare word. None may error — a rejected query costs a
// whole agent turn.
func TestParseDSLLenient(t *testing.T) {
	for _, s := range []string{
		`url LIKE '%validate-account%' AND domain='botakstore.com'`,
		`url == 'api/v1/validate-account'`,
		`url == 'https://botakstore.com/api/v1/validate-account'`,
		`url LIKE '%validate-account%' AND type='endpoint'`,
		`domain='botakstore.com'`,
		`url='api'`,
		`url="api"`,
		`url=api`,
		`validate-account`,
	} {
		if _, err := ParseDSL(s); err != nil {
			t.Errorf("ParseDSL(%q) = %v, want nil", s, err)
		}
	}
}
