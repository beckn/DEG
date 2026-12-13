package contractpolicyenforcer

// Tests for policy-cache revalidation: an in-place DeDi record rotation must
// be noticed after the revalidation interval, while an unchanged record keeps
// the compiled policy without downloading it again.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-policy-agent/opa/v1/rego"
)

const (
	revalidationPolicyA = `package test.policy

result := "A"
`
	revalidationPolicyB = `package test.policy

result := "B"
`
)

func evalPolicyResult(t *testing.T, pq rego.PreparedEvalQuery) string {
	t.Helper()
	rs, err := pq.Eval(context.Background())
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	if len(rs) == 0 || len(rs[0].Expressions) == 0 {
		t.Fatal("empty result set")
	}
	m, ok := rs[0].Expressions[0].Value.(map[string]interface{})
	if !ok {
		t.Fatalf("result = %T, want package map", rs[0].Expressions[0].Value)
	}
	got, _ := m["result"].(string)
	return got
}

// TestCache_RevalidatesInPlaceDediRotation is the regression test for the
// issue: the record URL stays the same, only its details change.
func TestCache_RevalidatesInPlaceDediRotation(t *testing.T) {
	bodyA := dediBody(t, map[string]string{"data_inline": revalidationPolicyA})
	bodyB := dediBody(t, map[string]string{"data_inline": revalidationPolicyB})

	var mu sync.Mutex
	body, etag := bodyA, `"v1"`
	var requests atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		mu.Lock()
		currentBody, currentTag := body, etag
		mu.Unlock()

		if r.Header.Get("If-None-Match") == currentTag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", currentTag)
		_, _ = w.Write([]byte(currentBody))
	}))
	t.Cleanup(srv.Close)

	cache := cacheForTest(t)
	query := "data.test.policy"

	pq, err := cache.GetOrCompile(context.Background(), srv.URL, query)
	if err != nil {
		t.Fatalf("initial compile: %v", err)
	}
	if got := evalPolicyResult(t, pq); got != "A" {
		t.Fatalf("initial policy result = %q, want A", got)
	}

	// Rotate the record in place: same URL, new content and ETag.
	mu.Lock()
	body, etag = bodyB, `"v2"`
	mu.Unlock()
	forceRevalidate(t, cache, srv.URL)

	pq, err = cache.GetOrCompile(context.Background(), srv.URL, query)
	if err != nil {
		t.Fatalf("revalidation: %v", err)
	}
	if got := evalPolicyResult(t, pq); got != "B" {
		t.Errorf("policy after rotation = %q, want B (stale A served)", got)
	}
	if requests.Load() < 2 {
		t.Errorf("requests = %d, want at least 2 (revalidation must hit the source)", requests.Load())
	}
}

// A 304 must refresh the entry without recompiling or re-downloading.
func TestCache_Revalidation304KeepsCachedPolicy(t *testing.T) {
	const etag = `"v1"`
	body := dediBody(t, map[string]string{"data_inline": revalidationPolicyA})

	var full, notModified atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == etag {
			notModified.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full.Add(1)
		w.Header().Set("ETag", etag)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	cache := cacheForTest(t)
	query := "data.test.policy"

	pq, err := cache.GetOrCompile(context.Background(), srv.URL, query)
	if err != nil {
		t.Fatalf("initial compile: %v", err)
	}
	if got := evalPolicyResult(t, pq); got != "A" {
		t.Fatalf("initial policy result = %q, want A", got)
	}

	forceRevalidate(t, cache, srv.URL)
	pq, err = cache.GetOrCompile(context.Background(), srv.URL, query)
	if err != nil {
		t.Fatalf("revalidation: %v", err)
	}
	if got := evalPolicyResult(t, pq); got != "A" {
		t.Errorf("policy after 304 = %q, want A", got)
	}
	if full.Load() != 1 || notModified.Load() != 1 {
		t.Errorf("full fetches = %d, 304s = %d; want 1 and 1", full.Load(), notModified.Load())
	}
}

// Rotating a DeDi record's data_url + checksum must replace the compiled
// policy after revalidation.
func TestCache_RevalidatesRotatedDediDataURL(t *testing.T) {
	var mu sync.Mutex
	regoBody := revalidationPolicyA
	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		current := regoBody
		mu.Unlock()
		_, _ = w.Write([]byte(current))
	}))
	t.Cleanup(dataSrv.Close)

	record := func(policy string) string {
		return dediBody(t, map[string]string{
			"data_url":               dataSrv.URL,
			"data_url_checksum":      sha256Hex(policy),
			"data_url_checksum_type": "sha256",
		})
	}

	var recordMu sync.Mutex
	dedi := record(revalidationPolicyA)
	dediSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordMu.Lock()
		current := dedi
		recordMu.Unlock()
		_, _ = w.Write([]byte(current))
	}))
	t.Cleanup(dediSrv.Close)

	cache := cacheForTest(t)
	query := "data.test.policy"

	pq, err := cache.GetOrCompile(context.Background(), dediSrv.URL, query)
	if err != nil {
		t.Fatalf("initial compile: %v", err)
	}
	if got := evalPolicyResult(t, pq); got != "A" {
		t.Fatalf("initial policy result = %q, want A", got)
	}

	// Rotate the policy artifact and the DeDi pointers in place.
	mu.Lock()
	regoBody = revalidationPolicyB
	mu.Unlock()
	recordMu.Lock()
	dedi = record(revalidationPolicyB)
	recordMu.Unlock()
	forceRevalidate(t, cache, dediSrv.URL)

	pq, err = cache.GetOrCompile(context.Background(), dediSrv.URL, query)
	if err != nil {
		t.Fatalf("revalidation: %v", err)
	}
	if got := evalPolicyResult(t, pq); got != "B" {
		t.Errorf("policy after data_url rotation = %q, want B", got)
	}
}

// A checksum mismatch discovered during revalidation must be surfaced, not
// hidden by serving the superseded policy.
func TestCache_RevalidationIntegrityFailureIsSurfaced(t *testing.T) {
	var mu sync.Mutex
	regoBody := revalidationPolicyA
	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		current := regoBody
		mu.Unlock()
		_, _ = w.Write([]byte(current))
	}))
	t.Cleanup(dataSrv.Close)

	validRecord := dediBody(t, map[string]string{
		"data_url":               dataSrv.URL,
		"data_url_checksum":      sha256Hex(revalidationPolicyA),
		"data_url_checksum_type": "sha256",
	})
	badRecord := dediBody(t, map[string]string{
		"data_url":               dataSrv.URL,
		"data_url_checksum":      sha256Hex(revalidationPolicyB), // wrong for A
		"data_url_checksum_type": "sha256",
	})

	var recordMu sync.Mutex
	dedi := validRecord
	dediSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordMu.Lock()
		current := dedi
		recordMu.Unlock()
		_, _ = w.Write([]byte(current))
	}))
	t.Cleanup(dediSrv.Close)

	cache := cacheForTest(t)
	query := "data.test.policy"

	if _, err := cache.GetOrCompile(context.Background(), dediSrv.URL, query); err != nil {
		t.Fatalf("initial compile: %v", err)
	}

	recordMu.Lock()
	dedi = badRecord
	recordMu.Unlock()
	forceRevalidate(t, cache, dediSrv.URL)

	_, err := cache.GetOrCompile(context.Background(), dediSrv.URL, query)
	if err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("want checksum mismatch on revalidation, got %v", err)
	}

	// The failure is negative-cached so the next message does not hammer the
	// registry, and the stale policy is not served.
	_, err = cache.GetOrCompile(context.Background(), dediSrv.URL, query)
	if err == nil || !strings.Contains(err.Error(), "cached failure") {
		t.Errorf("second call should report the cached failure, got %v", err)
	}
}

// A transient revalidation failure may keep serving the last verified policy
// until the hard TTL expires; after that, the failure becomes final.
func TestCache_TransientRevalidationFailureServesStale(t *testing.T) {
	var fail atomic.Bool
	body := dediBody(t, map[string]string{"data_inline": revalidationPolicyA})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	cache := cacheForTest(t)
	query := "data.test.policy"

	if _, err := cache.GetOrCompile(context.Background(), srv.URL, query); err != nil {
		t.Fatalf("initial compile: %v", err)
	}

	fail.Store(true)
	forceRevalidate(t, cache, srv.URL)
	pq, err := cache.GetOrCompile(context.Background(), srv.URL, query)
	if err != nil {
		t.Fatalf("transient failure must serve the cached policy, got: %v", err)
	}
	if got := evalPolicyResult(t, pq); got != "A" {
		t.Errorf("cached policy result = %q, want A", got)
	}

	// Once the hard TTL has elapsed, the same outage must fail closed.
	cache.mu.Lock()
	entry := cache.entries[srv.URL]
	entry.fetchedAt = time.Now().Add(-MinCacheTTL - time.Minute)
	entry.revalidateAt = time.Now().Add(-time.Second)
	cache.mu.Unlock()

	if _, err := cache.GetOrCompile(context.Background(), srv.URL, query); err == nil {
		t.Error("expected error after hard TTL expired during an outage")
	}
}

func TestParseDediRecord_TTL(t *testing.T) {
	details, ttl, ok := parseDediRecord([]byte(`{"data":{"ttl":600,"details":{"data_inline":"x"}}}`))
	if !ok || details == nil {
		t.Fatal("expected a DeDi record")
	}
	if ttl != 10*time.Minute {
		t.Errorf("ttl = %s, want 10m", ttl)
	}

	_, ttl, ok = parseDediRecord([]byte(`{"data":{"ttl":"120","details":{"data_inline":"x"}}}`))
	if !ok || ttl != 2*time.Minute {
		t.Errorf("string ttl = %s (ok=%v), want 2m", ttl, ok)
	}
}

func TestParseConfig_RevalidateInterval(t *testing.T) {
	cfg, err := ParseConfig(map[string]string{
		"outputPath":         "x.y",
		"outputMode":         "raw",
		"revalidateInterval": "5m",
	})
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.RevalidateInterval != 5*time.Minute {
		t.Errorf("RevalidateInterval = %s, want 5m", cfg.RevalidateInterval)
	}

	// The default is DeDi's advertised freshness.
	cfg, err = ParseConfig(map[string]string{"outputPath": "x.y", "outputMode": "raw"})
	if err != nil {
		t.Fatalf("ParseConfig defaults: %v", err)
	}
	if cfg.RevalidateInterval != DefaultRevalidateInterval {
		t.Errorf("default RevalidateInterval = %s, want %s", cfg.RevalidateInterval, DefaultRevalidateInterval)
	}

	// 0 explicitly disables revalidation.
	cfg, err = ParseConfig(map[string]string{
		"outputPath":         "x.y",
		"outputMode":         "raw",
		"revalidateInterval": "0",
	})
	if err != nil || cfg.RevalidateInterval != 0 {
		t.Errorf("revalidateInterval 0: got %s, err %v; want 0 and no error", cfg.RevalidateInterval, err)
	}

	if _, err := ParseConfig(map[string]string{
		"outputPath":         "x.y",
		"outputMode":         "raw",
		"revalidateInterval": "10s",
	}); err == nil {
		t.Error("expected error for revalidateInterval below MinRevalidateInterval")
	}
	if _, err := ParseConfig(map[string]string{
		"outputPath":         "x.y",
		"outputMode":         "raw",
		"revalidateInterval": "-1m",
	}); err == nil {
		t.Error("expected error for negative revalidateInterval")
	}
}
