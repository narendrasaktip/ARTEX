package server

import "testing"

// The worker rootfs is read-only, so an install only works into /workspace
// (PYTHONPATH, npm prefix) and only if its registry is reachable through the
// per-task egress proxy. Both halves are one-liners in the spec, so a missing
// entry fails silently at runtime with EROFS or a 403 dressed as "network
// error". This asserts the allowlist still carries every package source.
func TestToolAssetDomainsCoverPackageSources(t *testing.T) {
	need := []string{
		"pypi.org", "files.pythonhosted.org",
		"registry.npmjs.org",
		"deb.debian.org", "security.debian.org",
		"github.com", "codeload.github.com", "objects.githubusercontent.com",
		"proxy.golang.org",
	}
	have := make(map[string]bool, len(toolAssetDomains))
	for _, d := range toolAssetDomains {
		if have[d] {
			t.Errorf("duplicate tool asset domain %q", d)
		}
		have[d] = true
	}
	for _, d := range need {
		if !have[d] {
			t.Errorf("toolAssetDomains is missing %q: the proxy denies it and the install fails as a network error", d)
		}
	}
}
