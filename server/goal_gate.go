package server

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"

	pgdb "github.com/Autumn-27/artex/db"
)

// Ambiguity gate (ouroboros take, #99): a task goal must name a concrete target
// and be long enough to carry a testable objective before any token is spent.
// The live failure this guards against: a benchmark task whose goal named no
// target URL passed creation silently and the planner sent every worker to an
// unrelated asset. A goal that is deliberately target-less (pure analysis over
// provided material) can opt out with the literal marker [targetless].
var (
	goalMinLen = 80

	goalTargetlessRE = regexp.MustCompile(`\[targetless\]`)
	goalURLRE        = regexp.MustCompile(`(?i)\bhttps?://\S+`)
	goalDomainRE     = regexp.MustCompile(`(?i)\b[a-z0-9][a-z0-9-]{1,61}\.[a-z]{2,}(:[0-9]+)?(/\S*)?\b`)
	goalIPv4RE       = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}(:\d+)?\b`)
	goalLocalhostRE  = regexp.MustCompile(`(?i)\blocalhost:[0-9]+\b`)
	goalPathRE       = regexp.MustCompile(`(?i)(^|\s)/[a-z0-9_-]+(/[a-z0-9_.-]+)+`)
)

// goalGateCheck returns a descriptive error when the goal is too ambiguous to
// dispatch workers against. Order: explicit opt-out, length floor, target
// presence (URL, domain, IPv4, localhost:port, or absolute path).
func goalGateCheck(goal string) error {
	g := strings.TrimSpace(goal)
	if goalTargetlessRE.MatchString(g) {
		return nil
	}
	if len(g) < goalMinLen {
		return errors.New("goal is too short to carry a testable objective (min 80 chars): name the target and what counts as success; add the literal marker [targetless] only for genuinely target-less analysis tasks")
	}
	if goalURLRE.MatchString(g) || goalDomainRE.MatchString(g) ||
		goalIPv4RE.MatchString(g) || goalLocalhostRE.MatchString(g) || goalPathRE.MatchString(g) {
		return nil
	}
	return errors.New("goal names no target: include the URL/host/IP/path under test (or the literal marker [targetless] for target-less analysis tasks) so workers cannot be dispatched against an unrelated asset")
}

// goalScopeTarget is one operator-approved scope entry derived from the goal.
type goalScopeTarget struct {
	Kind  string
	Value string
}

// maxGoalScopeTargets bounds how many hosts one goal may auto-approve.
const maxGoalScopeTargets = 10

// goalScopeTargets extracts the hosts an operator already named in the goal so
// they can be written as operator-approved task_scope rows at creation. The
// operator typed the target, so it is operator intent — without this every new
// task starts with an empty allowlist and the sandbox proxy denies everything
// until someone approves scope by hand.
// Hostnames become precise "subdomain" rows (not root_domain: the goal names a
// host, not a whole tree). IP literals become "ip" rows. Paths and localhost
// carry no routable host and are skipped.
func goalScopeTargets(goal string) []goalScopeTarget {
	g := strings.TrimSpace(goal)
	if goalTargetlessRE.MatchString(g) {
		return nil
	}
	seen := map[string]bool{}
	out := make([]goalScopeTarget, 0, 4)
	add := func(kind, value string) {
		value = strings.ToLower(strings.TrimSpace(value))
		value = strings.TrimSuffix(value, ".")
		if value == "" || seen[value] || len(out) >= maxGoalScopeTargets {
			return
		}
		seen[value] = true
		out = append(out, goalScopeTarget{Kind: kind, Value: value})
	}
	// A named host approves its registrable root: the operator named the site, and
	// an approved root already covers every subdomain in the egress policy, so the
	// exact host would only cost extra rows. PSL keeps shared suffixes apart
	// (user.github.io stays user.github.io). Unclassifiable hosts stay themselves.
	addHost := func(host string) {
		host = strings.ToLower(host)
		if net.ParseIP(host) != nil {
			add("ip", host)
			return
		}
		add("host", host)
	}
	for _, raw := range goalURLRE.FindAllString(g, -1) {
		u, err := url.Parse(strings.TrimRight(raw, ".,;)"))
		if err != nil {
			continue
		}
		host := u.Hostname()
		if host == "" || strings.EqualFold(host, "localhost") {
			continue
		}
		addHost(host)
	}
	for _, raw := range goalIPv4RE.FindAllString(g, -1) {
		host := raw
		if h, _, err := net.SplitHostPort(raw); err == nil {
			host = h
		}
		if net.ParseIP(host) != nil {
			add("ip", host)
		}
	}
	for _, raw := range goalDomainRE.FindAllString(g, -1) {
		host := raw
		if h, _, err := net.SplitHostPort(raw); err == nil {
			host = h
		}
		if i := strings.IndexByte(host, '/'); i >= 0 {
			host = host[:i]
		}
		if host == "" || net.ParseIP(host) != nil || strings.EqualFold(host, "localhost") {
			continue
		}
		addHost(host)
	}
	// goalDomainRE cannot cross a dot, so "sepatu.cicuci.com" also yields the
	// partial "sepatu.cicuci", and "a.example.com" also yields "example.com".
	// Drop any candidate that is a dot-fragment (prefix or suffix) of another.
	kept := make([]goalScopeTarget, 0, len(out))
	for _, cand := range out {
		shadowed := false
		for _, other := range out {
			if other.Value == cand.Value {
				continue
			}
			if strings.HasPrefix(other.Value, cand.Value+".") ||
				strings.HasSuffix(other.Value, "."+cand.Value) {
				shadowed = true
				break
			}
		}
		if !shadowed {
			kept = append(kept, cand)
		}
	}
	// Approve the registrable root of every surviving host: an approved root
	// already covers all its subdomains in the egress policy, so the exact host
	// would only add rows. PSL keeps shared suffixes apart (user.github.io stays
	// user.github.io); an unclassifiable host stays itself.
	out = out[:0]
	seen = map[string]bool{}
	for _, cand := range kept {
		kind, value := cand.Kind, cand.Value
		if kind == "host" {
			kind, value = "root_domain", cand.Value
			if root, _ := pgdb.RootDomain(value); root != "" {
				value = root
			}
		}
		// "a.b.example.co.uk" also yields the fragment "example.co"; the longer
		// root wins.
		shadowed := false
		for _, done := range out {
			if strings.HasSuffix(done.Value, "."+value) || strings.HasPrefix(done.Value, value+".") {
				shadowed = true
				break
			}
		}
		if shadowed || seen[value] || len(out) >= maxGoalScopeTargets {
			continue
		}
		seen[value] = true
		out = append(out, goalScopeTarget{Kind: kind, Value: value})
	}
	return out
}
