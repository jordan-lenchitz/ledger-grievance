package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/sony/gobreaker"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const (
	defaultPkgsiteCacheTTL    = 5 * time.Minute
	defaultPkgsiteHealthTTL   = 15 * time.Second
	defaultPkgsiteCacheMaxLen = 512
)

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

type PkgsiteService interface {
	GetPackage(ctx context.Context, path string) (*domain.Package, error)
	GetModule(ctx context.Context, path string) (*domain.Module, error)
	GetVersions(ctx context.Context, path string) (*domain.PaginatedResponse[domain.ModuleVersion], error)
	GetSymbols(ctx context.Context, path string) (*domain.PackageSymbols, error)
	GetImportedBy(ctx context.Context, path string) (*domain.PackageImportedBy, error)
	GetVulns(ctx context.Context, path string) (*domain.PaginatedResponse[domain.Vulnerability], error)
	Search(ctx context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error)
	CheckHealth(ctx context.Context) error
}

type pkgsiteService struct {
	baseURL       string
	client        *http.Client
	cb            *gobreaker.CircuitBreaker
	cache         *pkgsiteCache
	healthMu      sync.RWMutex
	healthExpires time.Time
	healthErr     error
}

func NewPkgsiteService(baseURL string) PkgsiteService {
	if baseURL == "" {
		baseURL = "https://pkg.go.dev/v1beta"
	}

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

	return &pkgsiteService{
		baseURL: baseURL,
		client: &http.Client{
			Transport: otelhttp.NewTransport(transport),
			Timeout:   10 * time.Second,
		},
		cb:    cb,
		cache: newPkgsiteCache(defaultPkgsiteCacheTTL, defaultPkgsiteCacheMaxLen),
	}
}

func (s *pkgsiteService) get(ctx context.Context, endpoint string, result any) error {
	if s.cache != nil {
		if cached, ok := s.cache.get(endpoint); ok {
			return json.Unmarshal(cached, result)
		}
	}

	_, err := s.cb.Execute(func() (any, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+endpoint, nil)
		if err != nil {
			return nil, err
		}

		resp, err := s.client.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("not found")
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("api error: %d", resp.StatusCode)
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(body, result); err != nil {
			return nil, err
		}
		if s.cache != nil {
			s.cache.set(endpoint, body)
		}
		return nil, nil
	})
	return err
}

func (s *pkgsiteService) GetPackage(ctx context.Context, path string) (*domain.Package, error) {
	var pkg domain.Package
	err := s.get(ctx, "/package/"+path, &pkg)
	return &pkg, err
}

func (s *pkgsiteService) GetModule(ctx context.Context, path string) (*domain.Module, error) {
	var mod domain.Module
	err := s.get(ctx, "/module/"+path, &mod)
	return &mod, err
}

func (s *pkgsiteService) GetVersions(ctx context.Context, path string) (*domain.PaginatedResponse[domain.ModuleVersion], error) {
	var versions domain.PaginatedResponse[domain.ModuleVersion]
	err := s.get(ctx, "/versions/"+path, &versions)
	return &versions, err
}

func (s *pkgsiteService) GetSymbols(ctx context.Context, path string) (*domain.PackageSymbols, error) {
	var symbols domain.PackageSymbols
	err := s.get(ctx, "/symbols/"+path, &symbols)
	return &symbols, err
}

func (s *pkgsiteService) GetImportedBy(ctx context.Context, path string) (*domain.PackageImportedBy, error) {
	var importedBy domain.PackageImportedBy
	err := s.get(ctx, "/imported-by/"+path, &importedBy)
	return &importedBy, err
}

func (s *pkgsiteService) GetVulns(ctx context.Context, path string) (*domain.PaginatedResponse[domain.Vulnerability], error) {
	var vulns domain.PaginatedResponse[domain.Vulnerability]
	err := s.get(ctx, "/vulns/"+path, &vulns)
	return &vulns, err
}

func (s *pkgsiteService) Search(ctx context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error) {
	var search domain.PaginatedResponse[domain.SearchResult]
	err := s.get(ctx, "/search?q="+url.QueryEscape(query), &search)
	return &search, err
}

func (s *pkgsiteService) CheckHealth(ctx context.Context) error {
	now := time.Now()
	s.healthMu.RLock()
	if now.Before(s.healthExpires) {
		err := s.healthErr
		s.healthMu.RUnlock()
		return err
	}
	s.healthMu.RUnlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.baseURL+"/package/fmt", nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	var healthErr error
	if err != nil {
		healthErr = err
	} else {
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			healthErr = fmt.Errorf("pkgsite api returned %d", resp.StatusCode)
		}
	}

	s.healthMu.Lock()
	s.healthErr = healthErr
	s.healthExpires = time.Now().Add(defaultPkgsiteHealthTTL)
	s.healthMu.Unlock()

	return healthErr
}
