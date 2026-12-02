package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
)

type benchIncidentService struct{}

func (s *benchIncidentService) CreateIncident(_ context.Context, req domain.IncidentCreate) (*domain.Incident, error) {
	return &domain.Incident{
		ID:          1,
		ReporterID:  req.ReporterID,
		RecordedAt:  time.Unix(1700000000, 0),
		Subject:     req.Subject,
		Category:    req.Category,
		Severity:    req.Severity,
		Description: req.Description,
		Status:      domain.StatusReported,
	}, nil
}

func (s *benchIncidentService) GetIncident(_ context.Context, id uint64) (*domain.Incident, error) {
	return &domain.Incident{
		ID:         id,
		ReporterID: "jordan",
		RecordedAt: time.Unix(1700000000, 0),
		Subject:    "slow build",
		Status:     domain.StatusReported,
	}, nil
}

func (s *benchIncidentService) ListIncidents(_ context.Context, _ domain.ListParams) (domain.ListResult, error) {
	return domain.ListResult{
		Data: []domain.Incident{
			{ID: 1, ReporterID: "jordan", Subject: "slow build", Status: domain.StatusReported},
		},
		Total: 1,
	}, nil
}

func (s *benchIncidentService) PatchIncident(_ context.Context, id uint64, _ domain.IncidentPatch) (*domain.Incident, error) {
	return &domain.Incident{ID: id, Status: domain.StatusResolved}, nil
}

func (s *benchIncidentService) ArchiveIncident(_ context.Context, _ uint64) error {
	return nil
}

func (s *benchIncidentService) GetWholesomeCompliment(_ context.Context) (string, error) {
	return "You are wonderful!", nil
}

func (s *benchIncidentService) GetGopherWisdom(_ context.Context) (string, error) {
	return "Keep it simple.", nil
}

func (s *benchIncidentService) GetWholesomeBouquet(_ context.Context) (*domain.WholesomeBouquet, error) {
	return &domain.WholesomeBouquet{
		Message: "Here is a bouquet:",
		Items:   []domain.BouquetItem{{PackagePath: "fmt", Synopsis: "formatted I/O"}},
	}, nil
}

func (s *benchIncidentService) VouchIncident(_ context.Context, _ uint64) error {
	return nil
}

func (s *benchIncidentService) CheckHealth(_ context.Context) map[string]string {
	return map[string]string{"database": "healthy"}
}

func newBenchRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	NewIncidentHandler(&benchIncidentService{}).RegisterRoutes(r)
	return r
}

func BenchmarkHandler_CreateIncident(b *testing.B) {
	r := newBenchRouter()
	body := []byte(`{"reporter_id":"jordan","subject":"slow build","category":"technical","severity":2,"description":"ci is slow","assumed_good_intentions":true,"promised_to_be_kind_to_yourself":true}`)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
	}
}

func BenchmarkHandler_ListIncidents(b *testing.B) {
	r := newBenchRouter()
	req := httptest.NewRequest(http.MethodGet, "/incidents?limit=20&offset=0", nil)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
	}
}

func BenchmarkHandler_GetIncident(b *testing.B) {
	r := newBenchRouter()
	req := httptest.NewRequest(http.MethodGet, "/incidents/1", nil)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
	}
}

func BenchmarkHandler_GetBouquet(b *testing.B) {
	r := newBenchRouter()
	req := httptest.NewRequest(http.MethodGet, "/bouquet", nil)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
	}
}
