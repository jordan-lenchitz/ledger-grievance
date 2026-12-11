package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/sony/gobreaker"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"golang.org/x/sync/singleflight"
)

const (
	defaultPkgsiteBaseURL     = "https://pkg.go.dev/v1beta"
	defaultPkgsiteCacheTTL    = 5 * time.Minute
	defaultPkgsiteHealthTTL   = 15 * time.Second
	defaultPkgsiteCacheMaxLen = 512
)

// ErrPackageNotFound is returned when pkg.go.dev responds with 404 Not Found.
var ErrPackageNotFound = errors.New("package not found on pkg.go.dev")

// UpstreamStatusError represents a non-200 HTTP status returned by pkg.go.dev.
type UpstreamStatusError struct {
	Endpoint   string
	StatusCode int
}

func (e *UpstreamStatusError) Error() string {
	return fmt.Sprintf("pkgsite api error on %s: status %d", e.Endpoint, e.StatusCode)
}

type cacheEntry struct {
	data      []byte
	expiresAt time.Time
}

type pkgsiteCache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
	ttl     time.Duration
	maxLen  int
}

func newPkgsiteCache(ttl time.Duration, maxLen int) *pkgsiteCache {
	return &pkgsiteCache{
		entries: make(map[string]cacheEntry),
		ttl:     ttl,
		maxLen:  maxLen,
	}
}

func (c *pkgsiteCache) get(key string) ([]byte, bool) {
	now := time.Now()
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || now.After(entry.expiresAt) {
		return nil, false
	}
	return entry.data, true
}

func (c *pkgsiteCache) set(key string, data []byte) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.maxLen {
		for k, v := range c.entries {
			if now.After(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= c.maxLen {
			for k := range c.entries {
				delete(c.entries, k)
				break
			}
		}
	}
	copied := make([]byte, len(data))
	copy(copied, data)
	c.entries[key] = cacheEntry{
		data:      copied,
		expiresAt: now.Add(c.ttl),
	}
}

// PkgsiteOption configures a PkgsiteClient.
type PkgsiteOption func(*PkgsiteClient)

// WithBaseURL overrides the pkg.go.dev API base URL.
func WithBaseURL(baseURL string) PkgsiteOption {
	return func(c *PkgsiteClient) {
		if baseURL != "" {
			c.baseURL = baseURL
		}
	}
}

// WithHTTPClient overrides the underlying HTTP client.
func WithHTTPClient(client *http.Client) PkgsiteOption {
	return func(c *PkgsiteClient) {
		if client != nil {
			c.client = client
		}
	}
}

// WithCacheTTL overrides the in-memory response cache TTL.
func WithCacheTTL(ttl time.Duration) PkgsiteOption {
	return func(c *PkgsiteClient) {
		if ttl > 0 && c.cache != nil {
			c.cache.ttl = ttl
		}
	}
}

// WithHealthTTL overrides the cached health check TTL.
func WithHealthTTL(ttl time.Duration) PkgsiteOption {
	return func(c *PkgsiteClient) {
		if ttl > 0 {
			c.healthTTL = ttl
		}
	}
}

// PkgsiteClient queries the pkg.go.dev API with circuit breaking, bounded TTL caching,
// and singleflight request coalescing.
type PkgsiteClient struct {
	baseURL       string
	client        *http.Client
	cb            *gobreaker.CircuitBreaker
	cache         *pkgsiteCache
	flight        singleflight.Group
	healthFlight  singleflight.Group
	healthTTL     time.Duration
	healthMu      sync.RWMutex
	healthExpires time.Time
	healthErr     error
}

// NewPkgsiteClient constructs a concrete PkgsiteClient with sane defaults.
func NewPkgsiteClient(opts ...PkgsiteOption) *PkgsiteClient {
	cb := gobreaker.NewCircuitBreaker(gobreaker.Settings{
		Name:        "pkgsite-api",
		MaxRequests: 3,
		Interval:    10 * time.Second,
		Timeout:     30 * time.Second,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			failureRatio := float64(counts.TotalFailures) / float64(counts.Requests)
			return counts.Requests >= 5 && failureRatio >= 0.6
		},
	})

	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 20,
		IdleConnTimeout:     90 * time.Second,
	}

	c := &PkgsiteClient{
		baseURL: defaultPkgsiteBaseURL,
		client: &http.Client{
			Transport: otelhttp.NewTransport(transport),
			Timeout:   10 * time.Second,
		},
		cb:        cb,
		cache:     newPkgsiteCache(defaultPkgsiteCacheTTL, defaultPkgsiteCacheMaxLen),
		healthTTL: defaultPkgsiteHealthTTL,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

func (s *PkgsiteClient) get(ctx context.Context, endpoint string, result any) error {
	if s.cache != nil {
		if cached, ok := s.cache.get(endpoint); ok {
			return json.Unmarshal(cached, result)
		}
	}

	// Coalesce concurrent cache misses for the same endpoint into a single upstream request.
	ch := s.flight.DoChan(endpoint, func() (any, error) {
		if s.cache != nil {
			if cached, ok := s.cache.get(endpoint); ok {
				return cached, nil
			}
		}

		// Use a detached context bounded by the HTTP client timeout so one caller
		// canceling does not abort the shared in-flight request for other waiters.
		fetchCtx := context.WithoutCancel(ctx)
		return s.cb.Execute(func() (any, error) {
			req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, s.baseURL+endpoint, nil)
			if err != nil {
				return nil, err
			}

			resp, err := s.client.Do(req)
			if err != nil {
				return nil, err
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode == http.StatusNotFound {
				return nil, ErrPackageNotFound
			}
			if resp.StatusCode != http.StatusOK {
				return nil, &UpstreamStatusError{Endpoint: endpoint, StatusCode: resp.StatusCode}
			}

			body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			if err != nil {
				return nil, err
			}
			if s.cache != nil {
				s.cache.set(endpoint, body)
			}
			return body, nil
		})
	})

	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return res.Err
		}
		body, _ := res.Val.([]byte)
		return json.Unmarshal(body, result)
	}
}

func (s *PkgsiteClient) GetPackage(ctx context.Context, path string) (*domain.Package, error) {
	var pkg domain.Package
	err := s.get(ctx, "/package/"+path, &pkg)
	return &pkg, err
}

func (s *PkgsiteClient) GetModule(ctx context.Context, path string) (*domain.Module, error) {
	var mod domain.Module
	err := s.get(ctx, "/module/"+path, &mod)
	return &mod, err
}

func (s *PkgsiteClient) GetVersions(ctx context.Context, path string) (*domain.PaginatedResponse[domain.ModuleVersion], error) {
	var versions domain.PaginatedResponse[domain.ModuleVersion]
	err := s.get(ctx, "/versions/"+path, &versions)
	return &versions, err
}

func (s *PkgsiteClient) GetSymbols(ctx context.Context, path string) (*domain.PackageSymbols, error) {
	var symbols domain.PackageSymbols
	err := s.get(ctx, "/symbols/"+path, &symbols)
	return &symbols, err
}

func (s *PkgsiteClient) GetImportedBy(ctx context.Context, path string) (*domain.PackageImportedBy, error) {
	var importedBy domain.PackageImportedBy
	err := s.get(ctx, "/imported-by/"+path, &importedBy)
	return &importedBy, err
}

func (s *PkgsiteClient) GetVulns(ctx context.Context, path string) (*domain.PaginatedResponse[domain.Vulnerability], error) {
	var vulns domain.PaginatedResponse[domain.Vulnerability]
	err := s.get(ctx, "/vulns/"+path, &vulns)
	return &vulns, err
}

func (s *PkgsiteClient) Search(ctx context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error) {
	var search domain.PaginatedResponse[domain.SearchResult]
	err := s.get(ctx, "/search?q="+url.QueryEscape(query), &search)
	return &search, err
}

func (s *PkgsiteClient) CheckHealth(ctx context.Context) error {
	now := time.Now()
	s.healthMu.RLock()
	if now.Before(s.healthExpires) {
		err := s.healthErr
		s.healthMu.RUnlock()
		return err
	}
	s.healthMu.RUnlock()

	ch := s.healthFlight.DoChan("health", func() (any, error) {
		fetchCtx := context.WithoutCancel(ctx)
		req, err := http.NewRequestWithContext(fetchCtx, http.MethodHead, s.baseURL+"/package/fmt", nil)
		if err != nil {
			return nil, err
		}
		resp, err := s.client.Do(req)
		var healthErr error
		if err != nil {
			healthErr = err
		} else {
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				healthErr = &UpstreamStatusError{Endpoint: "/package/fmt", StatusCode: resp.StatusCode}
			}
		}

		s.healthMu.Lock()
		s.healthErr = healthErr
		s.healthExpires = time.Now().Add(s.healthTTL)
		s.healthMu.Unlock()

		return nil, healthErr
	})

	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		return res.Err
	}
}
