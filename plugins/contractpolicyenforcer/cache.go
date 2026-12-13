package contractpolicyenforcer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
)

// negativeCacheTTL bounds how long a failed resolution is remembered. While
// a failure is cached, messages referencing that policy URL get the cached
// error instead of re-hitting DeDi / the data_url host on every message.
const negativeCacheTTL = 5 * time.Minute

// cacheEntry holds a compiled OPA query and the identity of the source it was
// compiled from. The digest lets a revalidation notice that the same policy
// URL now points at different rego, while the HTTP validators let it confirm
// "unchanged" without downloading the record again.
type cacheEntry struct {
	pq           rego.PreparedEvalQuery
	query        string
	digest       string // sha256 of the resolved rego source
	dediKey      string // DeDi record details identity; empty for bare rego
	etag         string
	lastModified string
	fetchedAt    time.Time // last successful full resolution
	revalidateAt time.Time // when to re-check the source
}

// failEntry remembers a failed resolution (negative cache).
type failEntry struct {
	err      error
	failedAt time.Time
}

// PolicyCache is a TTL-based LRU cache for compiled rego policies, keyed by
// policy URL. A cache hit is served directly only until revalidateAt; after
// that the source is revalidated (conditionally when the server supports it)
// and the compiled policy is replaced if the resolved content changed.
type PolicyCache struct {
	mu                 sync.RWMutex
	entries            map[string]*cacheEntry
	failures           map[string]*failEntry
	maxSize            int
	ttl                time.Duration
	revalidateInterval time.Duration
	fetcher            *sourceFetcher
}

// NewPolicyCache creates a new cache sized and timed from the plugin config.
func NewPolicyCache(cfg *Config) *PolicyCache {
	return &PolicyCache{
		entries:            make(map[string]*cacheEntry),
		failures:           make(map[string]*failEntry),
		maxSize:            cfg.MaxCacheEntries,
		ttl:                cfg.CacheTTL,
		revalidateInterval: cfg.RevalidateInterval,
		fetcher: &sourceFetcher{
			timeout:     cfg.PolicyFetchTimeout,
			maxFileSize: cfg.MaxPolicySize,
			retries:     cfg.FetchRetries,
		},
	}
}

// GetOrCompile returns a compiled query for the given policy URL and OPA query path.
// Resolves (DeDi lookup and/or rego fetch) and compiles on cache miss, TTL
// expiry, or when revalidation finds that the source changed.
func (c *PolicyCache) GetOrCompile(ctx context.Context, url, query string) (rego.PreparedEvalQuery, error) {
	c.mu.RLock()
	var entry cacheEntry
	ok := false
	if e, found := c.entries[url]; found {
		entry = *e
		ok = true
	}
	var fail failEntry
	failed := false
	if f, found := c.failures[url]; found {
		fail = *f
		failed = true
	}
	c.mu.RUnlock()

	if ok && entry.query == query {
		if c.fresh(&entry) {
			return entry.pq, nil
		}
		if c.revalidateInterval > 0 {
			return c.revalidate(ctx, url, query)
		}
	}
	if failed && time.Since(fail.failedAt) < negativeCacheTTL {
		return rego.PreparedEvalQuery{}, fmt.Errorf("cached failure (retry after %s): %w",
			(negativeCacheTTL - time.Since(fail.failedAt)).Round(time.Second), fail.err)
	}

	return c.resolveAndCompile(ctx, url, query)
}

// fresh reports whether an entry may be served without touching the network.
func (c *PolicyCache) fresh(entry *cacheEntry) bool {
	if c.revalidateInterval <= 0 {
		return time.Since(entry.fetchedAt) < c.ttl
	}
	return time.Now().Before(entry.revalidateAt)
}

// revalidate re-checks a cached policy URL and applies an in-place rotation.
func (c *PolicyCache) revalidate(ctx context.Context, url, query string) (rego.PreparedEvalQuery, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[url]
	if !ok || entry.query != query {
		return c.resolveAndCompileLocked(ctx, url, query)
	}
	if c.fresh(entry) {
		return entry.pq, nil
	}

	resolved, err := c.fetcher.resolvePolicy(ctx, url, fetchConditions{
		etag:         entry.etag,
		lastModified: entry.lastModified,
	})
	if err != nil {
		// A transient outage must not throw away a still-usable policy. Keep
		// serving it until the hard TTL expires; an integrity or protocol
		// error is not transient and is surfaced immediately (fail-closed).
		if isTransient(err) && time.Since(entry.fetchedAt) < c.ttl {
			entry.revalidateAt = time.Now().Add(c.retryDelay())
			return entry.pq, nil
		}
		delete(c.entries, url)
		c.failures[url] = &failEntry{err: err, failedAt: time.Now()}
		return rego.PreparedEvalQuery{}, err
	}

	now := time.Now()
	if resolved.notModified || resolved.digest == entry.digest {
		// Same content: refresh freshness without recompiling.
		entry.etag = firstNonEmpty(resolved.etag, entry.etag)
		entry.lastModified = firstNonEmpty(resolved.lastModified, entry.lastModified)
		if !resolved.notModified {
			entry.dediKey = resolved.dediKey
		}
		entry.fetchedAt = now
		entry.revalidateAt = now.Add(c.nextRevalidate(resolved.maxAge))
		return entry.pq, nil
	}

	pq, err := preparePolicy(ctx, resolved.source, query)
	if err != nil {
		err = fmt.Errorf("compile %s: %w", url, err)
		delete(c.entries, url)
		c.failures[url] = &failEntry{err: err, failedAt: now}
		return rego.PreparedEvalQuery{}, err
	}

	c.evictIfFull()
	delete(c.failures, url)
	c.entries[url] = &cacheEntry{
		pq:           pq,
		query:        query,
		digest:       resolved.digest,
		dediKey:      resolved.dediKey,
		etag:         resolved.etag,
		lastModified: resolved.lastModified,
		fetchedAt:    now,
		revalidateAt: now.Add(c.nextRevalidate(resolved.maxAge)),
	}
	return pq, nil
}

func (c *PolicyCache) resolveAndCompile(ctx context.Context, url, query string) (rego.PreparedEvalQuery, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resolveAndCompileLocked(ctx, url, query)
}

// resolveAndCompileLocked performs a full, unconditional resolution. The
// caller must hold c.mu.
func (c *PolicyCache) resolveAndCompileLocked(ctx context.Context, url, query string) (rego.PreparedEvalQuery, error) {
	// Double-check both caches after acquiring the write lock.
	if entry, ok := c.entries[url]; ok && entry.query == query && c.fresh(entry) {
		return entry.pq, nil
	}
	if fail, ok := c.failures[url]; ok && time.Since(fail.failedAt) < negativeCacheTTL {
		return rego.PreparedEvalQuery{}, fail.err
	}

	resolved, err := c.fetcher.resolvePolicy(ctx, url, fetchConditions{})
	if err != nil {
		c.failures[url] = &failEntry{err: err, failedAt: time.Now()}
		return rego.PreparedEvalQuery{}, err
	}

	pq, compileErr := preparePolicy(ctx, resolved.source, query)
	if compileErr != nil {
		compileErr = fmt.Errorf("compile %s: %w", url, compileErr)
		c.failures[url] = &failEntry{err: compileErr, failedAt: time.Now()}
		return rego.PreparedEvalQuery{}, compileErr
	}

	c.evictIfFull()
	delete(c.failures, url)
	now := time.Now()
	c.entries[url] = &cacheEntry{
		pq:           pq,
		query:        query,
		digest:       resolved.digest,
		dediKey:      resolved.dediKey,
		etag:         resolved.etag,
		lastModified: resolved.lastModified,
		fetchedAt:    now,
		revalidateAt: now.Add(c.nextRevalidate(resolved.maxAge)),
	}
	return pq, nil
}

// preparePolicy compiles a rego source and prepares the requested OPA query.
func preparePolicy(ctx context.Context, source, query string) (rego.PreparedEvalQuery, error) {
	compiler, err := ast.CompileModulesWithOpt(map[string]string{"policy.rego": source}, ast.CompileOpts{})
	if err != nil {
		return rego.PreparedEvalQuery{}, err
	}

	return rego.New(
		rego.Query(query),
		rego.Compiler(compiler),
	).PrepareForEval(ctx)
}

// nextRevalidate computes the next revalidation time, honouring a shorter
// server freshness hint and never exceeding the hard cache TTL.
func (c *PolicyCache) nextRevalidate(maxAge time.Duration) time.Duration {
	if c.revalidateInterval <= 0 {
		return 0
	}
	d := c.revalidateInterval
	if maxAge > 0 && maxAge < d {
		d = maxAge
	}
	if d < MinRevalidateInterval {
		d = MinRevalidateInterval
	}
	if c.ttl > 0 && c.ttl < d {
		d = c.ttl
	}
	return d
}

// retryDelay is how long to wait before re-attempting a failed revalidation.
func (c *PolicyCache) retryDelay() time.Duration {
	d := time.Minute
	if c.revalidateInterval > 0 && c.revalidateInterval < d {
		d = c.revalidateInterval
	}
	if c.ttl > 0 && c.ttl < d {
		d = c.ttl
	}
	if d < time.Second {
		d = time.Second
	}
	return d
}

// evictIfFull drops the oldest entry once the cache is at capacity.
func (c *PolicyCache) evictIfFull() {
	if c.maxSize <= 0 || len(c.entries) < c.maxSize {
		return
	}
	var oldestKey string
	var oldestTime time.Time
	for k, v := range c.entries {
		if oldestKey == "" || v.fetchedAt.Before(oldestTime) {
			oldestKey = k
			oldestTime = v.fetchedAt
		}
	}
	if oldestKey != "" {
		delete(c.entries, oldestKey)
	}
}

// isTransient reports whether a resolution error may heal on a later attempt.
func isTransient(err error) bool {
	var t *transientError
	return errors.As(err, &t)
}
