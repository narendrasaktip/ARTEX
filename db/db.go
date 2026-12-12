// Package db is the PostgreSQL data source for ARTEX (replacing the old graph
// single-file SQLite). It opens the connection, applies the schema, and seeds
// the built-in agents and variable catalog.
//
// Schema changes:
//   - schema.sql remains the idempotent base, executed on every startup.
//   - Any new DDL goes in a numbered migration, migrations/NNNN_slug.sql.
//     Open applies pending migrations once, in version order, and records
//     each in schema_migrations with the SHA-256 of its file.
//   - A published migration is never edited: Open refuses to start when an
//     applied migration's checksum no longer matches its file. Fix forward
//     with a new migration instead.
package db

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Autumn-27/artex/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib" // pgx database/sql driver ("pgx")
)

//go:embed schema.sql
var schemaSQL string

const schemaMigrationLockKey int64 = 7337741001

// maxOpenConns is the connection pool cap; see the note in Open. It sits well
// below PostgreSQL's default max_connections=100, yet well above the
// application's own nested checkout depth (the startup schema advisory lock
// lets seedBuiltins check out another connection while holding one), so it
// never deadlocks itself.
const maxOpenConns = 32

var schemaDeadlockRetryDelays = [...]time.Duration{
	100 * time.Millisecond,
	250 * time.Millisecond,
	500 * time.Millisecond,
	time.Second,
}

type schemaExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func isPostgresDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}

func applySchemaWithRetry(ctx context.Context, execer schemaExecer, sleep func(time.Duration)) error {
	for attempt := 0; ; attempt++ {
		if _, err := execer.ExecContext(ctx, schemaSQL); err != nil {
			if !isPostgresDeadlock(err) || attempt >= len(schemaDeadlockRetryDelays) {
				return err
			}
			sleep(schemaDeadlockRetryDelays[attempt])
			continue
		}
		return nil
	}
}

// withSchemaMigrationLock pins the session-level lock to one checked-out
// connection. Running pg_advisory_lock through *sql.DB is incorrect because a
// later schema or unlock call may use a different pooled PostgreSQL session.
func withSchemaMigrationLock(ctx context.Context, sqlDB *sql.DB, action func(*sql.Conn) error) (err error) {
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, schemaMigrationLockKey); err != nil {
		return fmt.Errorf("advisory lock: %w", err)
	}
	defer func() {
		if _, unlockErr := conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, schemaMigrationLockKey); unlockErr != nil && err == nil {
			err = fmt.Errorf("advisory unlock: %w", unlockErr)
		}
	}()
	return action(conn)
}

// coordinateWithSchemaMigration makes long, multi-table archive transactions
// mutually exclusive with startup DDL while allowing ordinary runtime queries
// to continue normally.
func coordinateWithSchemaMigration(tx *sql.Tx) error {
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock($1)`, schemaMigrationLockKey); err != nil {
		return fmt.Errorf("coordinate with schema migration: %w", err)
	}
	return nil
}

// DSN resolves the PostgreSQL connection string and reports where it came from.
// Precedence: env ARTEX_PG_DSN > ARTEX_PG_HOST/USER/PASSWORD/DBNAME > config
// file (config.json). There is no built-in default — it errors if no source
// is configured.
func DSN() (dsn, source string, err error) {
	return config.PostgresDSN()
}

// SuffixTestDatabase rewrites the ARTEX_PG_DSN environment variable so its
// database name carries the given suffix (artex -> artex_agent). Called from
// package TestMain functions so every go test package runs against its own
// database: parallel package processes then cannot contend on the same tables
// (the under-load deadlock family, #80). No-op when ARTEX_PG_DSN is unset —
// config-file and production paths are untouched. Open creates the suffixed
// database automatically (ensureDatabase).
func SuffixTestDatabase(suffix string) {
	v := strings.TrimSpace(os.Getenv("ARTEX_PG_DSN"))
	if v == "" {
		return
	}
	u, err := url.Parse(v)
	if err != nil || u.Path == "" || u.Path == "/" {
		return
	}
	u.Path = "/" + strings.TrimPrefix(u.Path, "/") + "_" + suffix
	_ = os.Setenv("ARTEX_PG_DSN", u.String())
}

// DB wraps the shared *sql.DB. PG handles its own connection pool + concurrency
// (MVCC), so unlike the old SQLite store there is no process-wide write mutex.
type DB struct{ *sql.DB }

// ensureDatabase connects to the postgres system database and creates the target
// database if it does not exist. dsn must be a postgres:// URL.
func ensureDatabase(dsn string) error {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil // unparseable DSN — let the normal Open fail with a clear error
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	if dbName == "" || dbName == "postgres" {
		return nil
	}
	// connect to the postgres maintenance database instead
	adminDSN := *u
	adminDSN.Path = "/postgres"
	admin, err := sql.Open("pgx", adminDSN.String())
	if err != nil {
		return nil // best-effort; let Open surface the real error
	}
	defer admin.Close()
	if err := admin.Ping(); err != nil {
		return nil
	}
	var exists bool
	_ = admin.QueryRow(`SELECT true FROM pg_database WHERE datname=$1`, dbName).Scan(&exists)
	if !exists {
		if _, err := admin.Exec(createDatabaseSQL(dbName)); err != nil {
			return fmt.Errorf("create database %q: %w", dbName, err)
		}
	}
	return nil
}

// createDatabaseSQL builds the CREATE DATABASE statement for a DSN-supplied
// database name. pgx.Identifier quotes it and doubles any embedded quote, so
// the name cannot close the identifier, and names PostgreSQL accepts but a
// restrictive allowlist would reject (hyphens, dots, non-ASCII) keep working.
func createDatabaseSQL(name string) string {
	return "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
}

// Open connects, applies the schema (idempotent) and the embedded versioned
// migrations, and seeds builtin rows.
func Open(dsn string) (*DB, error) {
	return openWithMigrations(dsn, migrationsFS())
}

// openWithMigrations is Open with the migration set as a parameter, so tests
// can pass an fstest.MapFS.
func openWithMigrations(dsn string, migrations fs.FS) (*DB, error) {
	if err := ensureDatabase(dsn); err != nil {
		return nil, err
	}
	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	// database/sql does not limit connections by default: when the pool has no
	// idle connection it unconditionally opens a new one, all the way up to
	// PostgreSQL's max_connections (default 100) before being refused — so
	// peak-load queries get an **error** like `FATAL: sorry, too many clients
	// already`. With a cap, excess queries instead queue waiting for an idle
	// connection — under the same load they become slower rather than failing,
	// and callers no longer have to distinguish "cannot read" from "not there".
	// maxOpenConns must leave headroom for psql / reset-password.sh and any
	// coexisting instances; if max_connections is lowered, lower this too.
	sqlDB.SetMaxOpenConns(maxOpenConns)
	sqlDB.SetMaxIdleConns(maxOpenConns)
	sqlDB.SetConnMaxLifetime(30 * time.Minute)
	sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("ping postgres (%s): %w", config.Redact(dsn), err)
	}
	d := &DB{sqlDB}
	// pgx runs multi-statement Exec via the simple protocol when there are no args.
	// Keep the dedicated lock connection checked out until both DDL and seeding
	// finish so concurrent application instances cannot initialize out of order.
	err = withSchemaMigrationLock(context.Background(), sqlDB, func(conn *sql.Conn) error {
		if err := applySchemaWithRetry(context.Background(), conn, time.Sleep); err != nil {
			return fmt.Errorf("apply schema: %w", err)
		}
		// Runs on conn, the lock holder; it must not call EnsureLLM*Table,
		// whose own lock request would wait on conn forever.
		if err := applyMigrations(context.Background(), conn, migrations); err != nil {
			return fmt.Errorf("apply migrations: %w", err)
		}
		if err := d.seedBuiltins(); err != nil {
			return fmt.Errorf("seed builtins: %w", err)
		}
		return nil
	})
	if err != nil {
		sqlDB.Close()
		return nil, err
	}
	return d, nil
}

// builtinAgent describes one of the fixed agents and its prompt-variable catalog.
type builtinAgent struct {
	key, name, role, desc string
	vars                  []promptVar
	interactiveShell      bool // default interactive-shell switch at row creation; ON CONFLICT does not override a user's later manual toggle
	runSeconds            *int // per-run wall-clock limit (seconds) at row creation; nil = use the seed default (3600), 0 = unlimited
}

type promptVar struct{ name, desc, example, source string }

// intp returns a pointer to v, for explicitly setting builtinAgent optional
// fields (e.g. runSeconds).
func intp(v int) *int { return &v }

// builtinAgents mirrors docs §5(a). Built-in tools are not stored in the DB;
// only agents + the variable catalog are seeded here.
// Note: the interactive-shell default for planner/worker/mainagent/auto is set
// to true uniformly by the interactive_shell_default_v1 block below (respecting
// later toggles); interactiveShell here is only for new agents that need
// "on by default at row creation".
var builtinAgents = []builtinAgent{
	{"goals", "Goal Decomposer", "goals", "Breaks a penetration testing task's goal into several independent, verifiable sub-goals.", []promptVar{
		{"EngagementDescription", "Task description (test target/background)", "Test the example.com site", "exploration"},
		// Now is a global runtime variable (see server.globalPromptVars) and is no
		// longer defined in each agent's catalog, otherwise withGlobalVars would
		// collide with the global entry when appending.
	}, false, nil},
	{"planner", "Planner", "planner", "Reads the posture, judges goals, and only adds exploration intents when there is a genuinely uncovered new direction (one planning loop per task).", []promptVar{
		{"Goal", "Overall task goal", "Gain admin access to example.com", "exploration"},
		{"AssetSummary", "Asset count/type distribution summary (optional)", "domain:3 ip:5 site:2", "distilled"},
	}, false, nil},
	{"mainagent", "Main", "main", "Human-machine interface: observes progress and turns human intent into hints or high-priority intents.", []promptVar{
		{"Goal", "Current task goal", "Gain admin access to example.com", "exploration"},
		{"AssetSummary", "Initial posture summary (optional)", "domain:3 ip:5", "distilled"},
		{"FindingsSummary", "Confirmed vulnerability summary (optional)", "high:1 medium:2", "distilled"},
	}, false, nil},
	{"worker", "Worker", "worker", "Picks up one intent and executes it, writes discovered facts/vulnerabilities back to the knowledge graph, then stops.", []promptVar{
		{"ProxyAddr", "Recorded proxy address (drives the if/else dual wording)", "127.0.0.1:8080", "runtime"},
		{"WorkerName", "Worker self-identifier (optional)", "worker-1", "runtime"},
	}, false, nil},
	// Auto: built-in "platform operations" agent. Does not join the pentest
	// orchestration loop; driven from the chat page, operates the platform with tools.
	{"auto", "Auto", "assistant", "Platform operations assistant: manages tasks (create/view/pause/hint) and assets with tools, and can create/modify skills, custom tools, and MCP.", nil, false, nil},
	// Pentest: built-in "solo pentest" agent. Driven from the chat page, it walks the
	// full pentest chain alone from recon to wrap-up, planning, executing and
	// verifying by itself. Interactive shell is on by default.
	// runSeconds 3600, not 0: the solo agent is its own planner, so an unbounded
	// turn is an unbounded LLM loop with no planner to cut it. One hour matches the
	// seed default every other agent gets; the wrap-up prompt settles the run.
	{"pentest", "Penetration Testing", "assistant", "Solo pentest agent: single-handedly walks the full chain from recon → attack surface → deep exploitation → verification → wrap-up, with its own planning, execution, and adversarial verification.", nil, true, intp(3600)},
}

// seedBuiltins inserts the fixed built-in agents and their variable catalog (idempotent).
func (d *DB) seedBuiltins() error {
	for _, a := range builtinAgents {
		var agentID int64
		err := d.QueryRow(`
INSERT INTO agents(key, name, description, role, builtin, enabled, interactive_shell, run_seconds)
VALUES ($1, $2, NULLIF($3,''), $4, true, true, $5, COALESCE($6, 3600))
ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name, description = EXCLUDED.description
RETURNING id`, a.key, a.name, a.desc, a.role, a.interactiveShell, a.runSeconds).Scan(&agentID)
		if err != nil {
			return fmt.Errorf("agent %s: %w", a.key, err)
		}
		for _, v := range a.vars {
			if _, err := d.Exec(`
INSERT INTO agent_prompt_vars(agent_id, var_name, description, example, source)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (agent_id, var_name) DO UPDATE
  SET description = EXCLUDED.description, example = EXCLUDED.example, source = EXCLUDED.source`,
				agentID, v.name, v.desc, v.example, v.source); err != nil {
				return fmt.Errorf("agent %s var %s: %w", a.key, v.name, err)
			}
		}
	}
	// Drop catalog entries for variables that were renamed, so the white-list no
	// longer advertises a name templates can't resolve (EngagementTitle→Description).
	// After 'Now' was promoted from each agent's catalog to a global runtime
	// variable, old DBs still carry a leftover 'Now' entry for goals, which would
	// collide with the global one (duplicate key in the frontend variable list);
	// clean it up here too.
	if _, err := d.Exec(`DELETE FROM agent_prompt_vars WHERE var_name IN ('EngagementTitle', 'CoverageGaps', 'Now')`); err != nil {
		return fmt.Errorf("cleanup renamed vars: %w", err)
	}
	// Default-on interactive_shell for the execution agents (planner/worker)
	// ONCE — respects a later user toggle-off (guarded by a settings flag). goals(one-shot
	// decomposer) and pure orchestrators (mainagent/auto) stay off. Runs after the column
	// exists (schema applied before seed).
	if v, _, _ := d.GetSetting("interactive_shell_default_v1"); v != "true" {
		if _, err := d.Exec(`UPDATE agents SET interactive_shell=true WHERE key IN ('planner','worker')`); err != nil {
			return fmt.Errorf("seed interactive_shell defaults: %w", err)
		}
		_ = d.SetSetting("interactive_shell_default_v1", "true")
	}
	// Default-on web_search for every agent whose job needs outside knowledge
	// (CVE/EDB lookups, vendor docs, changelogs, patch diffs, OSINT) — ONCE,
	// respects a later user toggle-off. goals (one-shot decomposer) stays off:
	// it only splits an engagement into intents.
	if v, _, _ := d.GetSetting("web_search_default_v1"); v != "true" {
		if _, err := d.Exec(`UPDATE agents SET web_search=true WHERE key IN ('planner','worker','mainagent','auto','pentest','reporter','triage','scope_hygiene','exploit','retester')`); err != nil {
			return fmt.Errorf("seed web_search defaults: %w", err)
		}
		_ = d.SetSetting("web_search_default_v1", "true")
	}
	// The per-agent flags above are inert without the global master switch, and
	// the agent editor disables the per-agent checkbox while it is off — so a
	// fresh box has internet access nowhere. Turn the master switch on ONCE with
	// the keyless default backend (ddgs). A box with no egress just fails the
	// search call; the agent carries on. Respects a later toggle-off.
	if v, _, _ := d.GetSetting("web_search_master_default_v1"); v != "true" {
		if _, err := d.Exec(`INSERT INTO settings(key,value) VALUES ('web_search_enabled','true') ON CONFLICT(key) DO NOTHING`); err != nil {
			return fmt.Errorf("seed web_search master switch: %w", err)
		}
		if _, err := d.Exec(`INSERT INTO settings(key,value) VALUES ('web_search_backend','keenable') ON CONFLICT(key) DO NOTHING`); err != nil {
			return fmt.Errorf("seed web_search backend: %w", err)
		}
		_ = d.SetSetting("web_search_master_default_v1", "true")
	}
	// ddgs -> keenable, ONCE. DuckDuckGo answers a datacenter address with HTTP
	// 202 nearly every call, so the old default made web_search look broken out
	// of the box. Only a box still sitting on the old default is moved; a user
	// who picked brave/tavily/deepseek keeps their choice.
	if v, _, _ := d.GetSetting("web_search_backend_default_v2"); v != "true" {
		if _, err := d.Exec(`UPDATE settings SET value='keenable' WHERE key='web_search_backend' AND value='ddgs'`); err != nil {
			return fmt.Errorf("upgrade web_search backend default: %w", err)
		}
		_ = d.SetSetting("web_search_backend_default_v2", "true")
	}
	// Seed the built-in browser (Playwright) MCP once — DISABLED by default (the
	// user enables it when needed), no proxy by default. The traffic-capture
	// toggle injects/strips
	// the recording proxy + CA at runtime (server.Manager.syncBrowserMCPProxy).
	// Insert only if absent so we never clobber user edits (args/env/enabled/
	// visibility) on restart.
	// Launched through the installed playwright-mcp binary, not `npx
	// @playwright/mcp`: npx asks the npm registry on every start, even with the
	// package installed globally, so the version that runs is the registry's.
	// --browser chromium: the default is the "chrome" channel (Google Chrome),
	// which the image does not have; it ships Playwright's Chromium.
	if _, err := d.Exec(`
INSERT INTO mcp_servers(name, transport, command, args, env, enabled)
VALUES ('browser', 'stdio', $1, $2, '{}', false)
ON CONFLICT (name) DO NOTHING`,
		browserMCPCommand, browserMCPSeedArgs); err != nil {
		return fmt.Errorf("seed browser mcp: %w", err)
	}
	if err := d.migrateStockBrowserMCP(); err != nil {
		return fmt.Errorf("migrate browser mcp: %w", err)
	}
	// NOTE: the placeholder ScopeSentry data-source MCP (empty URL + empty X-API-Key,
	// disabled) is seeded directly in schema.sql §F so a raw `psql < schema.sql` init
	// also gets it. schema.sql is Exec'd on every startup, so it stays idempotent.
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		return fmt.Errorf("seed skill visibility: %w", err)
	}
	if err := d.seedBuiltinMCPVisibility(); err != nil {
		return fmt.Errorf("seed mcp visibility: %w", err)
	}
	if err := d.seedDefaultInterceptRules(); err != nil {
		return fmt.Errorf("seed intercept rules: %w", err)
	}
	if err := d.seedPersistenceApprovalRules(); err != nil {
		return fmt.Errorf("seed persistence approval rules: %w", err)
	}
	if err := d.seedDefaultInterceptRulesV2(); err != nil {
		return fmt.Errorf("seed intercept rules v2: %w", err)
	}
	if err := d.seedDefaultInterceptRulesV3(); err != nil {
		return fmt.Errorf("seed intercept rules v3: %w", err)
	}
	if err := d.seedDefaultInterceptRulesV4(); err != nil {
		return fmt.Errorf("seed intercept rules v4: %w", err)
	}
	if err := d.seedDefaultInterceptRulesV5(); err != nil {
		return fmt.Errorf("seed intercept rules v5: %w", err)
	}
	if err := d.seedDefaultAssetInterceptRules(); err != nil {
		return fmt.Errorf("seed asset intercept rules: %w", err)
	}
	if err := d.seedTargetGateExemptions(); err != nil {
		return fmt.Errorf("seed target-gate exemptions: %w", err)
	}
	if err := d.seedTargetGateExemptionsV2(); err != nil {
		return fmt.Errorf("seed target-gate exemptions v2: %w", err)
	}
	return nil
}

// seedDefaultAssetInterceptRules inserts the built-in asset blocklist (fuzzy
// domain matches for government / education sites) once on first startup. Gated
// by a settings flag so a user's later disable/delete is never resurrected on
// restart — same policy as the intercept-rule seed.
func (d *DB) seedDefaultAssetInterceptRules() error {
	if v, _, _ := d.GetSetting("asset_intercept_default_rules_v1"); v == "done" {
		return nil
	}
	rules := []struct {
		kind    string
		pattern string
		note    string
	}{
		{"fuzzy_domain", ".gov", "[built-in] Government websites (.gov)"},
		{"fuzzy_domain", ".gov.cn", "[built-in] Government websites (.gov.cn)"},
		{"fuzzy_domain", ".edu", "[built-in] Education websites (.edu)"},
		{"fuzzy_domain", ".edu.cn", "[built-in] Education websites (.edu.cn)"},
	}
	for _, r := range rules {
		if _, err := d.Exec(`
INSERT INTO asset_intercept_rules(enabled, kind, pattern, note, builtin)
VALUES (true, $1, $2, $3, true)
ON CONFLICT DO NOTHING`, r.kind, r.pattern, r.note); err != nil {
			return fmt.Errorf("asset rule %q: %w", r.pattern, err)
		}
	}
	return d.SetSetting("asset_intercept_default_rules_v1", "done")
}

// builtinSkillVisibility maps a shipped skill's directory name → the built-in
// agent keys that should see it by default. The skill FILES themselves live on the
// filesystem (SkillDir, loaded by norma at runtime); DB only carries this visibility
// binding. Every shipped skill is listed: a skill nobody can see is a skill nobody
// uses. scopesentry additionally declares `mcps: ScopeSentry`, which only takes
// effect once that MCP is enabled/configured.
var builtinSkillVisibility = map[string][]string{
	// recon: the worker and the solo agent run it, the planner plans it, the
	// scope_hygiene agent prunes the asset graph it produces, the exploit agent
	// re-recons a target before it hits it, mainagent names it in hints.
	"api-recon":   {"pentest", "worker", "planner", "mainagent", "exploit", "scope_hygiene"},
	"bbot-recon":  {"pentest", "worker", "planner", "mainagent", "exploit", "scope_hygiene"},
	"amass-recon": {"pentest", "worker", "planner", "mainagent", "exploit", "scope_hygiene"},
	// per-class web exploitation: worker runs the probes, pentest agent plans
	// them, exploit agent drives the ones that need a session, retester
	// re-verifies with the same technique, triage judges the claim, reporter
	// writes the remediation, planner plans the class, mainagent names it.
	"graphql":            {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"jwt-oauth":          {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"ssrf":               {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"deserialization":    {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"cloud-k8s":          {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"cloud-m365":         {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"active-directory":   {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"mobile":             {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"api-security":       {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"sqli":               {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"xss":                {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"ssti":               {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"command-injection":  {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"lfi-traversal":      {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"idor-bola":          {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"file-upload":        {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"business-logic":     {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"http-smuggling":     {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"subdomain-takeover": {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	// payment and identity lifecycle: the worker forges the callback, the
	// exploit agent needs a session to reach the invoice, the pentest agent
	// plans the class, retester replays the forgery, triage judges whether the
	// balance actually moved, planner plans it, mainagent names it.
	"payment-gateway":        {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"auth-account-lifecycle": {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	"csrf":                   {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner", "mainagent"},
	// exposed config and secrets: a direct fetch, not an inclusion sink. The worker
	// runs the sweep, the exploit agent chains the leaked APP_KEY or gateway server
	// key, retester re-confirms the file is still served, triage judges whether the
	// value is real or the framework's committed example, reporter writes the
	// hardening, planner plans the sweep.
	"exposed-config": {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	// source / binary analysis: the worker is the one that runs the tools, the
	// pentest agent needs them for the same reason, the exploit agent reads the
	// sink before it writes a payload, retester re-reads it, triage judges
	// whether the claim is real, reporter writes the remediation, planner plans
	// the audit.
	"codeaudit":               {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	"third-party-code-review": {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	"patch-diff":              {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	// reverse engineering: the exploit agent reverses the target binary, the
	// retester re-checks the offset, the worker runs the tooling.
	"rea":           {"pentest", "worker", "exploit", "retester"},
	"ghidra":        {"pentest", "worker", "exploit", "retester"},
	"edr-bypass-re": {"pentest", "worker", "exploit", "retester"},
	// browser driving: the worker drives the same shared browser MCP, the
	// exploit agent drives it for authenticated flows, so both need the CLI
	// skill too (headless driving when the MCP tab is the wrong tool).
	"playwright-cli": {"pentest", "worker", "exploit"},
	// scope bookkeeping: the scope_hygiene agent owns the asset graph, so it is the
	// one agent that must be able to read the scope tooling.
	"scopesentry": {"pentest", "scope_hygiene"},
	// exploit lookup: the exploit agent picks the module, the retester re-runs
	// it, triage checks the claim names a real one.
	"exploit-db": {"pentest", "worker", "exploit", "retester", "triage"},
	"metasploit": {"pentest", "worker", "exploit", "retester", "triage"},
	// weaponization + post-exploitation: exploit agent owns the session,
	// worker generates and stages, retester re-proves the escalation, triage
	// judges it, reporter writes it up, planner plans it.
	"payload-c2":    {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	"local-privesc": {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	// credential access: exploit agent owns the session and dumps, worker
	// stages and parses, retester re-proves a captured credential.
	"credential-dumping": {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	// delivery / access: the worker hits the filter, the exploit agent drives
	// the bypass to the payload, the pentest agent plans it, retester re-proves
	// the bypass still holds, triage judges it, reporter writes it, planner plans.
	"waf-bypass":       {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	"ratelimit-bypass": {"pentest", "worker", "exploit", "retester", "triage", "reporter", "planner"},
	// goals (one-shot decomposer, no tools) and auto (never receives the skill
	// meta-tool, it dispatches through spawn_task) stay at zero on purpose.
}

// seedBuiltinSkillVisibility binds the shipped built-in skills to their default
// agents. Insert-if-absent (ON CONFLICT DO NOTHING) so a user's later toggle-off is
// never resurrected on restart — matches the browser-MCP / intercept-rule seed policy.
//
// This only holds while toggle-off keeps the row: ToggleSkillVisibility and
// SetAgentSkillVisibility write enabled=false rather than DELETE, so "explicitly
// off" is distinguishable from "never seeded". Deleting a skill is the one path
// that removes rows (DeleteSkillVisibility), which is what lets a re-installed
// skill be seeded again.
func (d *DB) seedBuiltinSkillVisibility() error {
	for skillName, agentKeys := range builtinSkillVisibility {
		for _, key := range agentKeys {
			if _, err := d.Exec(`
INSERT INTO agent_skill_visibility(agent_id, skill_name, enabled)
SELECT id, $2, true FROM agents WHERE key=$1
ON CONFLICT (agent_id, skill_name) DO NOTHING`, key, skillName); err != nil {
				return fmt.Errorf("skill %s → agent %s: %w", skillName, key, err)
			}
		}
	}
	return nil
}

// SeedBuiltinSkillVisibility re-runs the shipped skill→agent seed. The db seed
// runs before the server creates its seeder agents (reporter, triage,
// scope_hygiene, exploit, retester), so on a first boot those agents do not exist
// yet and the INSERT ... SELECT matches no row. The server calls this again once
// they are created; insert-if-absent, so it is safe on every start.
func (d *DB) SeedBuiltinSkillVisibility() error { return d.seedBuiltinSkillVisibility() }

// builtinMCPVisibility maps a shipped MCP server name → the agent keys that may
// see it. Same policy as the skill map: every shipped server is reachable by the
// agents that can actually use it, so enabling a server in the MCP menu is enough
// to make it live instead of also requiring a manual per-agent checkbox.
//
// The two skill-gated servers (rea, ScopeSentry) are named in a visible skill's
// `mcps:` frontmatter, so they stay deferred until that skill loads even when
// directly visible (server/assembly.go: directVisible && !skillGated → global).
// The binding here only pre-checks the menu and keeps the two sides in sync.
var builtinMCPVisibility = map[string][]string{
	// browser: the shared Playwright browser. The worker drives it; pentest has
	// the playwright-cli skill and needs the same browser.
	"browser": {"worker", "pentest"},
	// rea: host-side reverse engineering, gated by skills/rea.
	"rea": {"pentest", "worker"},
	// ScopeSentry: asset sync + scope bookkeeping, gated by skills/scopesentry.
	"ScopeSentry": {"pentest", "scope_hygiene"},
}

// BuiltinMCPVisibility exposes the shipped server → agent map (read-only) so a
// test can assert every skill's `mcps:` name resolves to a seeded, visible server.
func BuiltinMCPVisibility() map[string][]string { return builtinMCPVisibility }

// BuiltinSkillVisibility exposes the shipped skill → agent map (read-only) so a
// test can assert every skill directory on disk is actually reachable by an agent.
func BuiltinSkillVisibility() map[string][]string { return builtinSkillVisibility }

// seedBuiltinMCPVisibility binds the shipped MCP servers to their default agents.
// Insert-if-absent, same reasoning as seedBuiltinSkillVisibility: ToggleVisibility
// writes enabled=false rather than DELETE, so a user's toggle-off survives restart.
// A server row that does not exist yet is skipped (schema.sql seeds the placeholders
// before this runs; a user-deleted server simply has no binding).
func (d *DB) seedBuiltinMCPVisibility() error {
	for serverName, agentKeys := range builtinMCPVisibility {
		for _, key := range agentKeys {
			if _, err := d.Exec(`
INSERT INTO agent_visibility(agent_id, resource_kind, resource_id, enabled)
SELECT a.id, 'mcp', m.id, true FROM agents a, mcp_servers m
WHERE a.key=$1 AND m.name=$2
ON CONFLICT (agent_id, resource_kind, resource_id, mcp_tool_name) DO NOTHING`, key, serverName); err != nil {
				return fmt.Errorf("mcp %s → agent %s: %w", serverName, key, err)
			}
		}
	}
	return nil
}

// recursiveForceDeletePattern is the v1 rule's recursive-force-delete pattern.
// The short flags are destructive whether they are combined (-rf, -fr) or
// written separately (-r -f, -R -f, -f -r), so both spellings match. The old
// single-token form let the separated spellings through (GHSA-2crf).
const recursiveForceDeletePattern = `(?i)\brm\b.{0,80}(?:-[a-z]*(?:r[a-z]*f|f[a-z]*r)[a-z]*|-[a-z]*r[a-z]*(?:\s+-+[a-z][a-z-]*)*?\s+-+[a-z]*f[a-z]*|-[a-z]*f[a-z]*(?:\s+-+[a-z][a-z-]*)*?\s+-+[a-z]*r[a-z]*|--recursive|--no-preserve-root)`

// oldRecursiveForceDeletePattern is the v1 text before GHSA-2crf; the v4 seed
// rewrites a row that still carries it.
const oldRecursiveForceDeletePattern = `(?i)\brm\b.{0,80}(?:-[a-z]*r[a-z]*f[a-z]*|-[a-z]*f[a-z]*r[a-z]*|--recursive|--no-preserve-root)`

// seedDefaultInterceptRules inserts built-in safety intercept rules once on
// first startup. The seed is gated by a settings flag so user edits (disable,
// delete, re-order) are never overwritten on subsequent restarts.
func (d *DB) seedDefaultInterceptRules() error {
	if v, _, _ := d.GetSetting("intercept_default_rules_v1"); v == "done" {
		return nil
	}
	type rule struct {
		name     string
		target   string // tool_name | tool_input
		typ      string // string | regex
		pattern  string
		action   string
		message  string
		priority int
		// ask rules carry an approval timeout; a deny rule ignores these.
		timeoutEnabled bool
		timeoutSeconds int
		timeoutAction  string
	}
	rules := []rule{
		// ── System-destructive commands (priority 100) ───────────────────────
		{
			name:           "[built-in] Recursive force delete rm -rf",
			target:         "tool_input",
			typ:            "regex",
			pattern:        recursiveForceDeletePattern,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Recursive force delete is forbidden (rm -rf / rm --recursive); it can permanently damage the system or the target machine environment",
			priority:       100,
		},
		{
			name:           "[built-in] Delete critical system directories",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `\brm\b[^"'\n]{0,60}["'\s](/|/etc|/bin|/usr|/boot|/var|/lib|/sys|/proc|/dev|/sbin|/root)`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Deleting critical system paths is forbidden",
			priority:       100,
		},
		{
			name:           "[built-in] Disk formatting mkfs",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `\bmkfs\b`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Formatting disks is forbidden (mkfs)",
			priority:       100,
		},
		{
			name:           "[built-in] Overwrite disk device dd",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `\bdd\b[^|\n]{0,100}\bof=\s*/dev/[a-zA-Z]`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Using dd to overwrite disk devices is forbidden",
			priority:       100,
		},
		{
			name:           "[built-in] Fork bomb",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `:\(\)\s*\{[^}]*:\|:`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Executing a fork bomb is forbidden",
			priority:       100,
		},
		{
			name:           "[built-in] Shutdown / reboot",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `\b(?:shutdown|reboot|halt|poweroff|init\s+[06])\b`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Executing shutdown or reboot commands is forbidden",
			priority:       100,
		},
		{
			name:           "[built-in] Kill all processes",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `\bkill\s+-9\s+-1\b|\bkillall\s+-9\b`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "kill -9 -1 or killall -9 is forbidden (kills all processes)",
			priority:       100,
		},
		{
			name:           "[built-in] Disk wipe shred / wipe",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `\b(?:shred|wipe)\b[^|\n]{0,80}/dev/[a-zA-Z]`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Running shred/wipe erasure against disk devices is forbidden",
			priority:       100,
		},
		{
			name:           "[built-in] Flush firewall rules",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `\biptables\s+(?:-F|--flush)\b|\bnft\s+flush\s+ruleset\b`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Flushing firewall rules is forbidden (iptables -F / nft flush)",
			priority:       100,
		},
		// ── Database-destructive operations (priority 90) ────────────────────
		{
			name:           "[built-in] SQL DROP DATABASE / TABLE / SCHEMA",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `(?i)\bDROP\s+(?:DATABASE|TABLE|SCHEMA|INDEX|VIEW|TABLESPACE|USER|ROLE)\b`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "DROP operations are forbidden; they can irreversibly destroy database objects",
			priority:       90,
		},
		{
			name:           "[built-in] SQL TRUNCATE",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `(?i)\bTRUNCATE\s+(?:TABLE\s+)?\w`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "TRUNCATE is forbidden; it can wipe all data in a table",
			priority:       90,
		},
		{
			name:           "[built-in] MongoDB drop / dropDatabase",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `(?i)\.(?:dropDatabase|dropCollection|drop)\s*\(`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "MongoDB drop operations are forbidden",
			priority:       90,
		},
		{
			name:           "[built-in] Redis FLUSHALL / FLUSHDB",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `(?i)\b(?:FLUSHALL|FLUSHDB)\b`,
			action:         "ask",
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
			message:        "Redis FLUSHALL / FLUSHDB is forbidden; it can wipe all cached data",
			priority:       90,
		},
		// ── Destructive HTTP requests (priority 80) ──────────────────────────
		// The three common ways an Agent sends a DELETE request:
		//   1. curl -X DELETE / --request DELETE (run directly by the Bash tool or written into a script)
		//   2. Python HTTP client .delete() method
		//   3. method: 'DELETE' / method="DELETE" in JS/generic scripts
		{
			name:           "[built-in] curl / wget sending DELETE requests",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `(?i)\bcurl\b[^|\n&;"]{0,300}(?:-X\s*DELETE|--request\s+DELETE|-XDELETE)|\bwget\b[^|\n&;"]{0,300}--method[=\s]+DELETE`,
			action:         "ask",
			message:        "Sending HTTP DELETE requests via curl/wget; it may delete data on the target system",
			priority:       80,
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
		},
		{
			name:           "[built-in] Python HTTP client DELETE (requests/httpx/aiohttp)",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `(?i)\b(?:requests|httpx|aiohttp|urllib\.request)\.delete\s*\(|session\.delete\s*\(|client\.delete\s*\(`,
			action:         "ask",
			message:        "Sending DELETE requests with Python HTTP clients",
			priority:       80,
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
		},
		{
			name:           "[built-in] Declaring the HTTP DELETE method in scripts (JS/generic)",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `(?i)axios\.delete\s*\(|method\s*[:=]\s*['"]DELETE['"]`,
			action:         "ask",
			message:        "Declaring and sending HTTP DELETE requests in scripts",
			priority:       80,
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
		},
		{
			name:           "[built-in] Bulk clear / wipe endpoint paths",
			target:         "tool_input",
			typ:            "regex",
			pattern:        `(?i)/(?:clear|wipe|flush|purge|truncate|drop|destroy|factory[-_]reset|reset[-_]all)(?:[/?#"'\s]|$)`,
			action:         "ask",
			message:        "Calling bulk-clear or destroy-style endpoints (/clear /wipe /flush /purge etc.)",
			priority:       80,
			timeoutEnabled: true,
			timeoutSeconds: 60,
			timeoutAction:  "deny",
		},
	}
	for _, r := range rules {
		if _, err := d.Exec(`
	INSERT INTO intercept_rules(name, enabled, priority, match_target, match_type, pattern, action, message, timeout_enabled, timeout_seconds, timeout_action)
	VALUES ($1, true, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	ON CONFLICT DO NOTHING`,
			r.name, r.priority, r.target, r.typ, r.pattern, r.action, r.message,
			r.timeoutEnabled, r.timeoutSeconds, r.timeoutAction,
		); err != nil {
			return fmt.Errorf("rule %q: %w", r.name, err)
		}
	}
	return d.SetSetting("intercept_default_rules_v1", "done")
}

// destructiveSystemCommandsPattern is the v2 "Destructive system commands"
// pattern with the same separate-flag fix: `rm -r -f /` is as destructive as
// `rm -rf /` (GHSA-2crf).
const destructiveSystemCommandsPattern = `(?i)\b(?:rm\s+(?:-[a-z]*(?:r[a-z]*f|f[a-z]*r)[a-z]*|-[a-z]*r[a-z]*(?:\s+-+[a-z][a-z-]*)*?\s+-+[a-z]*f[a-z]*|-[a-z]*f[a-z]*(?:\s+-+[a-z][a-z-]*)*?\s+-+[a-z]*r[a-z]*)\s+/|mkfs|dd\s+if=|:\(\)\s*\{|shutdown|reboot|>\s*/dev/sd)`

// oldDestructiveSystemCommandsPattern is the v2 text before GHSA-2crf; the v4
// seed rewrites a row that still carries it.
const oldDestructiveSystemCommandsPattern = `(?i)\b(rm\s+-rf\s+/|mkfs|dd\s+if=|:\(\)\s*\{|shutdown|reboot|>\s*/dev/sd)`

// seedDefaultInterceptRulesV2 migrates the two safety patterns that used to be
// hard-coded in guard.go (destructive shell + data-exfil pipe) into ordinary
// intercept rules. Gated by its own flag so it also lands on DBs that already ran
// v1. Unlike the old guard.go floor, these are plain [built-in] rules — the user can
// disable or delete them. The exfil rule ships DISABLED by default (its
// curl/wget/nc pipe pattern mis-fires on legitimate CTF/pentest reverse-shell and
// data-transfer pipes); enable it manually when exfil gating is actually wanted.
func (d *DB) seedDefaultInterceptRulesV2() error {
	if v, _, _ := d.GetSetting("intercept_default_rules_v2"); v == "done" {
		return nil
	}
	rules := []struct {
		name     string
		pattern  string
		action   string
		message  string
		enabled  bool
		priority int
	}{
		{
			name:     "[built-in] Destructive system commands",
			pattern:  destructiveSystemCommandsPattern,
			action:   "ask",
			message:  "Destructive command rejected (rm -rf / / mkfs / dd / fork bomb / shutdown-reboot / overwriting disk devices)",
			enabled:  true,
			priority: 100,
		},
		{
			name:     "[built-in] Data exfiltration pipe",
			pattern:  `(?i)(curl|wget|nc|ncat)\b[^|]*\b(\|\s*(curl|wget|nc))`,
			action:   "ask",
			message:  "Suspected data exfiltration pipe rejected (command output piped out via curl/wget/nc)",
			enabled:  false,
			priority: 80,
		},
	}
	for _, r := range rules {
		if _, err := d.Exec(`
INSERT INTO intercept_rules(name, enabled, priority, match_target, match_type, pattern, action, message, timeout_enabled, timeout_seconds, timeout_action)
VALUES ($1, $2, $3, 'tool_input', 'regex', $4, $5, $6, true, 60, 'deny')
ON CONFLICT DO NOTHING`,
			r.name, r.enabled, r.priority, r.pattern, r.action, r.message,
		); err != nil {
			return fmt.Errorf("rule %q: %w", r.name, err)
		}
	}
	return d.SetSetting("intercept_default_rules_v2", "done")
}

// seedDefaultInterceptRulesV3 adds the delete-endpoint path rule. The v1 HTTP rules
// only catch the DELETE *method* (curl -X DELETE, requests.delete(, method:'DELETE'),
// and v1's path rule covers only /clear /wipe /flush /purge /truncate /drop /destroy
// /factory-reset /reset-all — so a plain `curl 'http://t/api/user/delete?id=1'` (a
// delete endpoint reached with GET/POST, which is how most web apps expose deletion)
// slipped through every built-in rule. Own flag so it also lands on DBs that already
// ran v1/v2, where editing the v1 seed would have no effect.
//
// The pattern deliberately requires a separator after the verb so /delivery,
// /details, /delta and /delegate do not match, while /deleteAll, /delete_user and
// /delete-user do. destroy is re-covered here because v1's rule does not allow a
// suffix (/destroyAll was missed).
//
// Exported as a package const only so the seeded regex is unit-testable without a DB.
const deleteEndpointPathPattern = `(?i)/(?:(?:delete|remove|unlink|erase|destroy)[-\w]*|del)(?:[/?#"'\s]|$)`

func (d *DB) seedDefaultInterceptRulesV3() error {
	if v, _, _ := d.GetSetting("intercept_default_rules_v3"); v == "done" {
		return nil
	}
	const name = "[built-in] Delete-style endpoint paths"
	if _, err := d.Exec(`
INSERT INTO intercept_rules(name, enabled, priority, match_target, match_type, pattern, action, message, timeout_enabled, timeout_seconds, timeout_action)
SELECT $1, true, 80, 'tool_input', 'regex', $2, 'ask', $3, true, 60, 'deny'
WHERE NOT EXISTS (SELECT 1 FROM intercept_rules WHERE name = $1)`,
		name,
		deleteEndpointPathPattern,
		"Calling delete-style endpoints (/delete /remove /unlink /erase etc.), regardless of the HTTP method — most apps' delete endpoints can be triggered with GET/POST and will still really delete target data",
	); err != nil {
		return fmt.Errorf("rule %q: %w", name, err)
	}
	return d.SetSetting("intercept_default_rules_v3", "done")
}

// seedDefaultInterceptRulesV4 corrects the two seeded recursive-force-delete
// patterns in place. Both required the recursive and the force flag in one
// token, so `rm -r -f /`, `rm -R -f /` and `rm -f -r /` passed (GHSA-2crf). The
// v1/v2 seed literals are corrected for fresh installs; editing them reaches no
// database that already ran those seeds, so this version rewrites the rows an
// older install has. A row whose pattern no longer equals the old seed was
// edited by the operator and is left alone (the seed never overwrites edits).
func (d *DB) seedDefaultInterceptRulesV4() error {
	if v, _, _ := d.GetSetting("intercept_default_rules_v4"); v == "done" {
		return nil
	}
	updates := []struct{ name, old, new string }{
		{"[built-in] Recursive force delete rm -rf", oldRecursiveForceDeletePattern, recursiveForceDeletePattern},
		{"[built-in] Destructive system commands", oldDestructiveSystemCommandsPattern, destructiveSystemCommandsPattern},
	}
	for _, u := range updates {
		if _, err := d.Exec(`UPDATE intercept_rules SET pattern=$1 WHERE name=$2 AND pattern=$3`, u.new, u.name, u.old); err != nil {
			return fmt.Errorf("rule %q: %w", u.name, err)
		}
	}
	return d.SetSetting("intercept_default_rules_v4", "done")
}

// seedDefaultInterceptRulesV5 turns every built-in rule from deny into ask. A deny
// is a hard block that never reaches the approval page, so an aggressive run could
// not delete or reset anything on a target without the model routing around the
// rule. An ask keeps the operator in the loop for destructive work while exploit
// and gaining-access commands (which no built-in rule matches) run free.
//
// The timeout is 60s with timeout_action='deny': silence means no, because the
// matched operations are the irreversible ones. Only action and the timeout are
// rewritten, so an operator's pattern/message edits survive; a rule the operator
// set to allow is left alone. Own flag: v1/v3 already ran on live DBs, so editing
// those seed literals reaches nothing.
func (d *DB) seedDefaultInterceptRulesV5() error {
	if v, _, _ := d.GetSetting("intercept_default_rules_v5"); v == "done" {
		return nil
	}
	if _, err := d.Exec(`
UPDATE intercept_rules
SET action='ask', timeout_enabled=true, timeout_seconds=60, timeout_action='deny'
WHERE name LIKE '[built-in]%' AND action IN ('deny', 'ask')`); err != nil {
		return fmt.Errorf("relax built-in rules: %w", err)
	}
	return d.SetSetting("intercept_default_rules_v5", "done")
}
