package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
)

type benchRepo struct{}

func (r *benchRepo) Create(_ context.Context, _ *domain.Incident) (uint64, error) {
	return 1, nil
}

func (r *benchRepo) GetByID(_ context.Context, id uint64) (*domain.Incident, error) {
	return &domain.Incident{
		ID:          id,
		ReporterID:  "jordan",
		RecordedAt:  time.Unix(1700000000, 0),
		Subject:     "slow build",
		Category:    "technical",
		Severity:    2,
		Description: "feeling tired from slow CI",
		Status:      domain.StatusReported,
	}, nil
}

func (r *benchRepo) List(_ context.Context, _ domain.ListParams) (domain.ListResult, error) {
	return domain.ListResult{Total: 4}, nil
}

func (r *benchRepo) Update(_ context.Context, _ uint64, _ domain.IncidentPatch) error {
	return nil
}

func (r *benchRepo) Archive(_ context.Context, _ uint64) error {
	return nil
}

type benchPkgsite struct {
	delay time.Duration
}

func (p *benchPkgsite) sleep(ctx context.Context) {
	if p.delay <= 0 {
		return
	}
	select {
	case <-time.After(p.delay):
	case <-ctx.Done():
	}
}

func (p *benchPkgsite) GetPackage(ctx context.Context, path string) (*domain.Package, error) {
	p.sleep(ctx)
	return &domain.Package{Path: path, IsStandardLibrary: true}, nil
}

func (p *benchPkgsite) GetModule(ctx context.Context, path string) (*domain.Module, error) {
	p.sleep(ctx)
	return &domain.Module{Path: path}, nil
}

func (p *benchPkgsite) GetVersions(ctx context.Context, _ string) (*domain.PaginatedResponse[domain.ModuleVersion], error) {
	p.sleep(ctx)
	return &domain.PaginatedResponse[domain.ModuleVersion]{
		Items: []domain.ModuleVersion{{Version: "v1.0.0", CommitTime: time.Now()}},
	}, nil
}

func (p *benchPkgsite) GetSymbols(ctx context.Context, _ string) (*domain.PackageSymbols, error) {
	p.sleep(ctx)
	res := &domain.PackageSymbols{}
	res.Symbols.Items = []domain.Symbol{{Name: "Println", Parent: "fmt", Synopsis: "formats"}}
	return res, nil
}

func (p *benchPkgsite) GetImportedBy(ctx context.Context, _ string) (*domain.PackageImportedBy, error) {
	p.sleep(ctx)
	return &domain.PackageImportedBy{Total: 1000}, nil
}

func (p *benchPkgsite) GetVulns(ctx context.Context, _ string) (*domain.PaginatedResponse[domain.Vulnerability], error) {
	p.sleep(ctx)
	return &domain.PaginatedResponse[domain.Vulnerability]{Total: 0}, nil
}

func (p *benchPkgsite) Search(ctx context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error) {
	p.sleep(ctx)
	return &domain.PaginatedResponse[domain.SearchResult]{
		Items: []domain.SearchResult{{PackagePath: "example.com/" + query, Synopsis: "wholesome"}},
		Total: 1,
	}, nil
}

func (p *benchPkgsite) CheckHealth(ctx context.Context) error {
	p.sleep(ctx)
	return nil
}

func BenchmarkCreateIncident(b *testing.B) {
	svc := NewIncidentService(&benchRepo{}, &benchPkgsite{})
	ctx := context.Background()
	evidence := "fmt"
	req := domain.IncidentCreate{
		ReporterID:                 "jordan",
		Subject:                    "slow build",
		Category:                   "technical",
		Severity:                   2,
		Description:                "feeling tired from slow CI",
		EvidenceURI:                &evidence,
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: true,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.CreateIncident(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetWholesomeBouquet(b *testing.B) {
	svc := NewIncidentService(&benchRepo{}, &benchPkgsite{})
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.GetWholesomeBouquet(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetWholesomeCompliment(b *testing.B) {
	svc := NewIncidentService(&benchRepo{}, &benchPkgsite{})
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.GetWholesomeCompliment(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPatchIncident(b *testing.B) {
	svc := NewIncidentService(&benchRepo{}, &benchPkgsite{})
	ctx := context.Background()
	status := domain.StatusResolved
	patch := domain.IncidentPatch{Status: &status}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.PatchIncident(ctx, 1, patch); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkContainsTrigger(b *testing.B) {
	desc := "The build pipeline has been really slow and everyone is feeling exhausted."
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = containsTrigger(desc)
	}
}

func BenchmarkPkgsiteService_CacheHit(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(domain.Package{Path: "fmt", IsStandardLibrary: true})
	}))
	defer srv.Close()

	svc := NewPkgsiteService(srv.URL)
	ctx := context.Background()
	if _, err := svc.GetPackage(ctx, "fmt"); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.GetPackage(ctx, "fmt"); err != nil {
			b.Fatal(err)
		}
	}
}
