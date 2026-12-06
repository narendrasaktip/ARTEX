package agent

import (
	"strings"
	"testing"
)

func TestUntrustedBodyStripsFence(t *testing.T) {
	out := "<<<UNTRUSTED_OUTPUT abc123>>>>\n" +
		untrustedPreamble + "\n" +
		"Error fetching URL: Get \"http://x\": egress denied: IP 1.2.3.4 is not in task scope CIDRs\n" +
		"<<<END_UNTRUSTED_OUTPUT abc123>>>>\n"
	got := untrustedBody(out)
	if strings.Contains(got, "UNTRUSTED_OUTPUT") || strings.Contains(got, untrustedPreamble) {
		t.Fatalf("fence/preamble survived: %q", got)
	}
	if !strings.Contains(got, "egress denied: IP 1.2.3.4") {
		t.Fatalf("error body lost: %q", got)
	}
}

func TestUntrustedBodyCaps(t *testing.T) {
	got := untrustedBody(strings.Repeat("a", 5000))
	if len(got) > 2100 || !strings.HasSuffix(got, "(truncated)") {
		t.Fatalf("not capped: len=%d", len(got))
	}
}

func TestRunRef(t *testing.T) {
	if got := runRef(RunInfo{TaskID: 1, IntentID: 571}); got != "[task #1][intent #571]" {
		t.Fatalf("got %q", got)
	}
	if got := runRef(RunInfo{SessionID: "conv-161"}); got != "[session conv-161]" {
		t.Fatalf("got %q", got)
	}
	if got := runRef(RunInfo{}); got != "" {
		t.Fatalf("got %q", got)
	}
}
