package contractpolicyenforcer

// Resolution of rego source from a payload policy URL.
//
// Two source shapes are supported:
//   - a bare .rego file served directly at the URL, and
//   - a DeDi public-dataset record (api.dedi.global lookup) whose details
//     carry the rego either inline (data_inline) or by reference (data_url,
//     with optional checksum verification).

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// retryBaseBackoff is the delay before the first retry; each further retry
// waits one multiple longer (500ms, 1s, ...). A var so tests can shrink it.
var retryBaseBackoff = 500 * time.Millisecond

// sourceFetcher fetches rego source over HTTP with bounded retries.
type sourceFetcher struct {
	timeout     time.Duration // per-attempt HTTP timeout
	maxFileSize int64
	retries     int // retries after the first attempt
}

// dediDetails is the subset of a DeDi public-dataset record we consume.
type dediDetails struct {
	DataURL             string `json:"data_url"`
	DataInline          string `json:"data_inline"`
	DataURLChecksum     string `json:"data_url_checksum"`
	DataURLChecksumType string `json:"data_url_checksum_type"`
}

// transientError marks a failure that may heal on a later attempt (network
// errors and HTTP 5xx). The cache uses it to decide whether a stale policy may
// still be served while the source is temporarily unreachable.
type transientError struct{ err error }

func (e *transientError) Error() string { return e.err.Error() }
func (e *transientError) Unwrap() error { return e.err }

// fetchConditions carries HTTP validators for a conditional request.
type fetchConditions struct {
	etag         string
	lastModified string
}

// fetchResult is one HTTP response, including the validators needed to
// revalidate it later.
type fetchResult struct {
	body         []byte
	notModified  bool
	etag         string
	lastModified string
	maxAge       time.Duration
}

// resolvedPolicy is the rego source behind a policy URL plus the metadata the
// cache needs to detect and apply an in-place change.
type resolvedPolicy struct {
	source       string
	digest       string // sha256 of source
	notModified  bool   // the conditional request returned 304
	dediKey      string // identity of the DeDi record details; empty for bare rego
	etag         string
	lastModified string
	maxAge       time.Duration // server freshness hint, if any
}

// ResolvePolicy returns the rego source referenced by policyURL, following a
// DeDi record indirection if the URL serves one.
func (f *sourceFetcher) ResolvePolicy(ctx context.Context, policyURL string) (string, error) {
	resolved, err := f.resolvePolicy(ctx, policyURL, fetchConditions{})
	if err != nil {
		return "", err
	}
	return resolved.source, nil
}

// resolvePolicy fetches policyURL, optionally conditionally, and follows a
// DeDi record to its data_url/data_inline. A 304 response returns a result
// with notModified set and no source.
func (f *sourceFetcher) resolvePolicy(ctx context.Context, policyURL string, cond fetchConditions) (*resolvedPolicy, error) {
	res, err := f.fetch(ctx, policyURL, cond)
	if err != nil {
		return nil, err
	}
	if res.notModified {
		return &resolvedPolicy{
			notModified:  true,
			etag:         res.etag,
			lastModified: res.lastModified,
			maxAge:       res.maxAge,
		}, nil
	}

	details, dediTTL, ok := parseDediRecord(res.body)
	if !ok {
		source := string(res.body) // bare rego file
		return &resolvedPolicy{
			source:       source,
			digest:       digestSource(source),
			etag:         res.etag,
			lastModified: res.lastModified,
			maxAge:       res.maxAge,
		}, nil
	}

	source, err := f.resolveDedi(ctx, details)
	if err != nil {
		return nil, err
	}
	return &resolvedPolicy{
		source:       source,
		digest:       digestSource(source),
		dediKey:      dediDetailsKey(details),
		etag:         res.etag,
		lastModified: res.lastModified,
		maxAge:       minPositive(res.maxAge, dediTTL),
	}, nil
}

// parseDediRecord detects a DeDi lookup response: a JSON envelope carrying
// data.details. Anything else (including bare rego, which is not JSON) is
// not a DeDi record. The registry's data.ttl, when present, is returned as
// a freshness hint.
func parseDediRecord(body []byte) (*dediDetails, time.Duration, bool) {
	var record struct {
		Data struct {
			Details *dediDetails `json:"details"`
			TTL     any          `json:"ttl"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &record); err != nil || record.Data.Details == nil {
		return nil, 0, false
	}
	return record.Data.Details, parseTTL(record.Data.TTL), true
}

// parseTTL accepts the numeric (or numeric-string) seconds DeDi advertises.
func parseTTL(v any) time.Duration {
	switch t := v.(type) {
	case float64:
		if t > 0 {
			return time.Duration(t) * time.Second
		}
	case string:
		if secs, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return 0
}

// dediDetailsKey identifies the content-pointer fields of a DeDi record. If
// any of them changes, the record has been rotated in place.
func dediDetailsKey(d *dediDetails) string {
	return strings.Join([]string{
		d.DataURL, d.DataInline, d.DataURLChecksum, d.DataURLChecksumType,
	}, "\x00")
}

// digestSource returns the sha256 hex digest of a resolved rego source.
func digestSource(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

// minPositive returns the smaller positive duration, or the non-zero one.
func minPositive(a, b time.Duration) time.Duration {
	switch {
	case a <= 0:
		return b
	case b <= 0:
		return a
	case a < b:
		return a
	default:
		return b
	}
}

// resolveDedi extracts the rego source from a DeDi record's details.
func (f *sourceFetcher) resolveDedi(ctx context.Context, d *dediDetails) (string, error) {
	switch {
	case d.DataURL != "" && d.DataInline != "":
		return "", fmt.Errorf("dedi record: exactly one of data_url and data_inline should be non-empty (both are set)")
	case d.DataURL == "" && d.DataInline == "":
		return "", fmt.Errorf("dedi record: exactly one of data_url and data_inline should be non-empty (both are empty)")
	case d.DataInline != "":
		return d.DataInline, nil
	}

	res, err := f.fetch(ctx, d.DataURL, fetchConditions{})
	if err != nil {
		return "", fmt.Errorf("dedi data_url not accessible: %w", err)
	}
	if d.DataURLChecksumType != "" {
		if err := verifyChecksum(res.body, d.DataURLChecksumType, d.DataURLChecksum); err != nil {
			return "", fmt.Errorf("dedi data_url integrity: %w", err)
		}
	}
	return string(res.body), nil
}

// verifyChecksum hashes data with the named algorithm and compares it with
// want (hex, case-insensitive, optional 0x prefix). The weak algorithms
// (md5, sha1) are accepted because the DeDi dataset schema allows them —
// this is integrity checking against the record, not cryptographic trust.
func verifyChecksum(data []byte, algo, want string) error {
	var h hash.Hash
	switch strings.ToLower(strings.TrimSpace(algo)) {
	case "sha256":
		h = sha256.New()
	case "sha384":
		h = sha512.New384()
	case "sha512":
		h = sha512.New()
	case "sha1":
		h = sha1.New()
	case "md5":
		h = md5.New()
	default:
		return fmt.Errorf("unsupported data_url_checksum_type %q", algo)
	}

	want = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(want), "0x"))
	if want == "" {
		return fmt.Errorf("data_url_checksum_type is %q but data_url_checksum is empty", algo)
	}
	h.Write(data)
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s mismatch: computed %s, record says %s", algo, got, want)
	}
	return nil
}

// fetch GETs url, optionally conditionally, retrying transient failures
// (network errors and HTTP 5xx) up to f.retries times with linear backoff.
// Other HTTP errors fail immediately — a 404 will not heal on retry.
func (f *sourceFetcher) fetch(ctx context.Context, url string, cond fetchConditions) (*fetchResult, error) {
	var lastErr error
	for attempt := 0; attempt <= f.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * retryBaseBackoff):
			}
		}
		res, retryable, err := f.fetchOnce(ctx, url, cond)
		if err == nil {
			return res, nil
		}
		if !retryable {
			return nil, err
		}
		lastErr = err
	}
	return nil, &transientError{fmt.Errorf("after %d attempts: %w", f.retries+1, lastErr)}
}

func (f *sourceFetcher) fetchOnce(ctx context.Context, url string, cond fetchConditions) (*fetchResult, bool, error) {
	reqCtx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	if cond.etag != "" {
		req.Header.Set("If-None-Match", cond.etag)
	}
	if cond.lastModified != "" {
		req.Header.Set("If-Modified-Since", cond.lastModified)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, true, err // network errors and timeouts are transient
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return &fetchResult{
			notModified:  true,
			etag:         firstNonEmpty(resp.Header.Get("ETag"), cond.etag),
			lastModified: firstNonEmpty(resp.Header.Get("Last-Modified"), cond.lastModified),
			maxAge:       responseMaxAge(resp.Header),
		}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode >= 500, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxFileSize))
	if err != nil {
		return nil, true, err
	}
	return &fetchResult{
		body:         body,
		etag:         resp.Header.Get("ETag"),
		lastModified: resp.Header.Get("Last-Modified"),
		maxAge:       responseMaxAge(resp.Header),
	}, false, nil
}

// responseMaxAge reads a server freshness hint from Cache-Control or Expires.
func responseMaxAge(h http.Header) time.Duration {
	if cc := h.Get("Cache-Control"); cc != "" {
		for _, part := range strings.Split(cc, ",") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(strings.ToLower(part), "max-age=") {
				if secs, err := strconv.Atoi(strings.TrimSpace(part[len("max-age="):])); err == nil && secs > 0 {
					return time.Duration(secs) * time.Second
				}
			}
		}
	}
	if exp := h.Get("Expires"); exp != "" {
		if t, err := http.ParseTime(exp); err == nil {
			if d := time.Until(t); d > 0 {
				return d
			}
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
