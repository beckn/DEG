package contractpolicyenforcer

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Config holds configuration for the ContractPolicyEnforcer plugin.
type Config struct {
	// Enabled controls whether the plugin is active.
	Enabled bool

	// Actions is the list of INJECTION actions — the beckn actions on which
	// the policy output (settlement / revenue flows) is written into the
	// message body at OutputPath. Entries match the message action exactly OR
	// the final segment of a compound action — "publish" matches both
	// "publish" and "catalog/publish".
	//
	// Empty = the step NEVER injects (a pure-enforcement step). OutputPath /
	// OutputMode are then not required. Set explicitly to "" in YAML to clear
	// the default. Default: ["on_status"].
	Actions []string

	// ViolationActions is the list of ENFORCEMENT actions: if the evaluated
	// policy reports a non-empty `violations` set for one of these actions,
	// the step returns an error and the message is NACKed. Enforcement is
	// fail-closed — on these actions a missing policy reference, a disallowed
	// policy URL, or a fetch/compile/eval failure also blocks the message
	// (otherwise enforcement could be bypassed by stripping the policy ref).
	//
	// INDEPENDENT of Actions — a step may enforce on actions where it does
	// NOT inject (e.g. select/init/confirm — check violations only, write
	// nothing) and inject on others (on_status). Actions NOT listed here keep
	// soft-failure behavior: the message passes through unmodified on any
	// problem.
	//
	// Comma-separated list in YAML, e.g. "select,init,confirm".
	// Default: empty (never enforce).
	ViolationActions []string

	// CacheTTL is the hard upper bound on how long a cached policy may be
	// served while its source cannot be revalidated. Successful revalidation
	// extends it; repeated transient failures stop being tolerated once this
	// much time has passed since the last successful resolution. Must be at
	// least MinCacheTTL. Default: 1 day.
	CacheTTL time.Duration

	// RevalidateInterval bounds how long a compiled policy may be served
	// without checking whether the source changed. On each expiry the policy
	// URL is re-requested conditionally (ETag / If-Modified-Since); a 304
	// keeps the compiled policy, while a changed record is re-resolved and
	// recompiled. This closes the in-place DeDi rotation gap without
	// re-downloading an unchanged policy. Set to 0 to disable revalidation
	// (entries then live for CacheTTL). Default: 10 minutes (the TTL DeDi
	// advertises).
	RevalidateInterval time.Duration

	// MaxCacheEntries is the LRU bound on cached compiled policies.
	// Default: 50.
	MaxCacheEntries int

	// PolicyFetchTimeout is the per-attempt HTTP timeout for fetching the
	// policy (or the DeDi record / data_url behind it). Default: 30 seconds.
	PolicyFetchTimeout time.Duration

	// FetchRetries is how many times a failed fetch (network error or HTTP
	// 5xx) is retried before the resolver gives up. 4xx responses fail
	// immediately — they will not heal on retry. Default: 2.
	FetchRetries int

	// MaxPolicySize is the maximum rego file size in bytes.
	// Default: 1 MB.
	MaxPolicySize int64

	// DebugLogging enables verbose logging.
	DebugLogging bool

	// AllowedPolicyURLPrefixes restricts which policy URLs the plugin
	// resolves: the payload's policy.url must start with one of these
	// prefixes. Empty = allow all. Comma-separated list in YAML, e.g.
	//   "https://api.dedi.global/dedi/lookup/indiaenergystack.in"
	AllowedPolicyURLPrefixes []string

	// ── output destination (REQUIRED in YAML — no code default) ─────────────
	//
	// OutputPath is the destination path within the message body where the
	// rego output is written. REQUIRED — every devkit MUST declare it
	// explicitly in its plugin config (e.g. set
	// "message.contract.contractAttributes.revenueFlows" for the legacy
	// shape). The plugin errors at startup if this is empty so no caller
	// silently relies on a hidden default.
	//
	// Path mini-grammar (dot-separated segments; brackets at the END of a
	// segment apply to the array stored under that key):
	//
	//   foo.bar              → property navigation (creates intermediate
	//                          objects as needed).
	//   foo[0]               → array positional index. Pads the array with
	//                          empty objects up to the index if shorter.
	//   foo[]                → array append. Always creates a new entry.
	//   foo[key=value]       → array find-or-create by key. If an entry
	//                          where obj[key]==value exists, navigate into
	//                          it. Otherwise create a new entry seeded
	//                          with {key: value} (and any EntryDefaults)
	//                          and navigate into that. Idempotent on retry.
	//
	// Examples:
	//   message.contract.contractAttributes.revenueFlows
	//   message.contract.consideration[id=auto-settlement-flows].considerationAttributes
	//   message.contract.commitments[0].offer.offerAttributes.revenueFlows
	OutputPath string

	// OutputMode controls how the rego result is shaped at OutputPath:
	//   "raw"    → write the rego array directly at the leaf (the legacy
	//              shape for contractAttributes.revenueFlows).
	//   "jsonld" → wrap as
	//                {"@context": <OutputContextURL?>, "@type": <OutputType>,
	//                 <OutputArrayKey>: <flows>}
	//              and write that object at the leaf. Suits JSON-LD-aware
	//              attribute containers (considerationAttributes, etc.).
	// REQUIRED — no code default.
	OutputMode string

	// OutputType is the @type written when OutputMode == "jsonld".
	// Optional in YAML; defaults to "RevenueFlow" if unset.
	OutputType string

	// OutputContextURL is the @context URL written when OutputMode == "jsonld".
	// Optional — if empty the @context key is omitted.
	OutputContextURL string

	// OutputArrayKey is the property name under which the rego array is
	// stored when OutputMode == "jsonld".
	// Optional in YAML; defaults to "revenueFlows" if unset.
	OutputArrayKey string

	// EntryDefaults is a JSON-encoded object merged into newly-created
	// array entries during path traversal (the [key=value] find-or-create
	// form). For example, '{"status":{"code":"SETTLED"}}' makes every new
	// Consideration entry carry the Beckn-required status field. Existing
	// entries are NOT modified.
	EntryDefaults string
}

// Output mode constants.
const (
	OutputModeRaw    = "raw"
	OutputModeJSONLD = "jsonld"
)

const (
	// MinCacheTTL is the lowest accepted cacheTTL. It is the hard limit on
	// serving a policy without a successful revalidation, so anything below
	// a day is rejected at startup.
	MinCacheTTL = 24 * time.Hour

	// DefaultRevalidateInterval matches the freshness DeDi advertises
	// (ttl: 600) and bounds how long an in-place record rotation can go
	// unnoticed.
	DefaultRevalidateInterval = 10 * time.Minute

	// MinRevalidateInterval prevents a misconfiguration from turning every
	// message into a registry request.
	MinRevalidateInterval = 30 * time.Second
)

// DefaultConfig returns a Config seeded with sensible defaults for the
// non-primary fields. Primary behavior knobs (OutputPath, OutputMode) are
// intentionally left empty — ParseConfig requires them in the YAML.
func DefaultConfig() *Config {
	return &Config{
		Enabled:            true,
		Actions:            []string{"on_status"},
		CacheTTL:           MinCacheTTL,
		RevalidateInterval: DefaultRevalidateInterval,
		MaxCacheEntries:    50,
		PolicyFetchTimeout: 30 * time.Second,
		FetchRetries:       2,
		MaxPolicySize:      1 << 20, // 1 MB
		DebugLogging:       false,
		// OutputPath / OutputMode: required, no default.
		OutputType:     "RevenueFlow",
		OutputArrayKey: "revenueFlows",
	}
}

// ParseConfig parses the plugin configuration map.
func ParseConfig(cfg map[string]string) (*Config, error) {
	config := DefaultConfig()

	if enabled, ok := cfg["enabled"]; ok {
		config.Enabled = enabled == "true" || enabled == "1"
	}

	// `actions` are the injection actions. When the key is PRESENT (even as
	// an empty string) it replaces the default — so `actions: ""` explicitly
	// clears injection for a pure-enforcement step. When absent, the default
	// (["on_status"]) stands.
	if actions, ok := cfg["actions"]; ok {
		config.Actions = splitCSV(actions)
	}

	if actions, ok := cfg["violationActions"]; ok {
		config.ViolationActions = splitCSV(actions)
	}

	if ttl, ok := cfg["cacheTTL"]; ok && ttl != "" {
		d, err := parseSecondsOrDuration(ttl)
		if err != nil {
			return nil, fmt.Errorf("contractpolicyenforcer: invalid cacheTTL %q: %w", ttl, err)
		}
		config.CacheTTL = d
	}

	if v, ok := cfg["revalidateInterval"]; ok && v != "" {
		d, err := parseSecondsOrDuration(v)
		if err != nil {
			return nil, fmt.Errorf("contractpolicyenforcer: invalid revalidateInterval %q: %w", v, err)
		}
		if d < 0 {
			return nil, fmt.Errorf("contractpolicyenforcer: invalid revalidateInterval %q (want >= 0)", v)
		}
		if d > 0 && d < MinRevalidateInterval {
			return nil, fmt.Errorf(
				"contractpolicyenforcer: revalidateInterval %s is below the minimum %s (set 0 to disable)",
				d, MinRevalidateInterval)
		}
		config.RevalidateInterval = d
	}

	if max, ok := cfg["maxCacheEntries"]; ok && max != "" {
		n, err := strconv.Atoi(max)
		if err != nil {
			return nil, err
		}
		config.MaxCacheEntries = n
	}

	if debug, ok := cfg["debugLogging"]; ok {
		config.DebugLogging = debug == "true" || debug == "1"
	}

	if r, ok := cfg["fetchRetries"]; ok && r != "" {
		n, err := strconv.Atoi(r)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("contractpolicyenforcer: invalid fetchRetries %q (want integer >= 0)", r)
		}
		config.FetchRetries = n
	}

	if prefixes, ok := cfg["allowedPolicyUrlPrefixes"]; ok && prefixes != "" {
		for _, p := range strings.Split(prefixes, ",") {
			p = strings.TrimSpace(p)
			if p != "" {
				config.AllowedPolicyURLPrefixes = append(config.AllowedPolicyURLPrefixes, p)
			}
		}
	}

	if p, ok := cfg["outputPath"]; ok {
		config.OutputPath = strings.TrimSpace(p)
	}

	if m, ok := cfg["outputMode"]; ok {
		m = strings.TrimSpace(m)
		switch m {
		case OutputModeRaw, OutputModeJSONLD, "":
			config.OutputMode = m
		default:
			return nil, fmt.Errorf("contractpolicyenforcer: invalid outputMode %q (allowed: %q, %q)",
				m, OutputModeRaw, OutputModeJSONLD)
		}
	}

	if t, ok := cfg["outputType"]; ok && strings.TrimSpace(t) != "" {
		config.OutputType = strings.TrimSpace(t)
	}

	if u, ok := cfg["outputContextURL"]; ok {
		config.OutputContextURL = strings.TrimSpace(u)
	}

	if k, ok := cfg["outputArrayKey"]; ok && strings.TrimSpace(k) != "" {
		config.OutputArrayKey = strings.TrimSpace(k)
	}

	if d, ok := cfg["entryDefaults"]; ok {
		config.EntryDefaults = strings.TrimSpace(d)
	}

	// Output destination is required ONLY when the step injects — i.e. when
	// `actions` (the injection actions) is non-empty. A pure-enforcement step
	// (actions empty, violationActions set) writes nothing to the payload and
	// needs no outputPath/outputMode. Enforcement and injection are
	// independent, so violationActions need NOT be a subset of actions.
	if len(config.Actions) > 0 {
		if config.OutputPath == "" {
			return nil, fmt.Errorf(
				"contractpolicyenforcer: outputPath is required when actions is non-empty (injection) — e.g. " +
					"\"message.contract.contractAttributes.revenueFlows\" or " +
					"\"message.contract.consideration[id=auto-settlement-flows].considerationAttributes\"")
		}
		if config.OutputMode == "" {
			return nil, fmt.Errorf(
				"contractpolicyenforcer: outputMode is required when actions is non-empty (allowed: %q, %q)",
				OutputModeRaw, OutputModeJSONLD)
		}
	}
	if config.CacheTTL < MinCacheTTL {
		return nil, fmt.Errorf(
			"contractpolicyenforcer: cacheTTL %s is below the minimum %s (policies are fetched from a registry; short TTLs hammer it)",
			config.CacheTTL, MinCacheTTL)
	}

	return config, nil
}

// parseSecondsOrDuration accepts a bare number (seconds) or a Go duration
// string such as "10m".
func parseSecondsOrDuration(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if secs, err := strconv.Atoi(v); err == nil {
		return time.Duration(secs) * time.Second, nil
	}
	return time.ParseDuration(v)
}

// splitCSV splits a comma-separated config value, trimming whitespace and
// dropping empty entries. Returns nil for an empty/blank input.
func splitCSV(s string) []string {
	var out []string
	for _, a := range strings.Split(s, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// matchesAction reports whether the action is in the list. A list entry
// matches the action exactly or its final compound segment, so "publish"
// covers the compound "catalog/publish" form.
func matchesAction(list []string, action string) bool {
	last := action
	if i := strings.LastIndex(action, "/"); i >= 0 {
		last = action[i+1:]
	}
	for _, a := range list {
		if a == action || a == last {
			return true
		}
	}
	return false
}

// IsActionEnabled checks if the given action is in the configured list.
func (c *Config) IsActionEnabled(action string) bool {
	return matchesAction(c.Actions, action)
}

// IsViolationEnforced reports whether policy violations must block the
// message (NACK) for the given action.
func (c *Config) IsViolationEnforced(action string) bool {
	return matchesAction(c.ViolationActions, action)
}

// IsPolicyURLAllowed checks if the policy URL starts with one of the
// configured prefixes. Returns true if no restriction is configured.
func (c *Config) IsPolicyURLAllowed(url string) bool {
	if len(c.AllowedPolicyURLPrefixes) == 0 {
		return true
	}
	for _, p := range c.AllowedPolicyURLPrefixes {
		if strings.HasPrefix(url, p) {
			return true
		}
	}
	return false
}
