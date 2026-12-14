package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeIncidentStore struct {
	createFn  func(ctx context.Context, inc *domain.Incident) (uint64, error)
	getByIDFn func(ctx context.Context, id uint64) (*domain.Incident, error)
	listFn    func(ctx context.Context, params domain.ListParams) (domain.ListResult, error)
	updateFn  func(ctx context.Context, id uint64, patch domain.IncidentPatch) error
	archiveFn func(ctx context.Context, id uint64) error
}

func (f *fakeIncidentStore) Create(ctx context.Context, inc *domain.Incident) (uint64, error) {
	if f.createFn != nil {
		return f.createFn(ctx, inc)
	}
	return 1, nil
}

func (f *fakeIncidentStore) GetByID(ctx context.Context, id uint64) (*domain.Incident, error) {
	if f.getByIDFn != nil {
		return f.getByIDFn(ctx, id)
	}
	return &domain.Incident{ID: id}, nil
}

func (f *fakeIncidentStore) List(ctx context.Context, params domain.ListParams) (domain.ListResult, error) {
	if f.listFn != nil {
		return f.listFn(ctx, params)
	}
	return domain.ListResult{}, nil
}

func (f *fakeIncidentStore) Update(ctx context.Context, id uint64, patch domain.IncidentPatch) error {
	if f.updateFn != nil {
		return f.updateFn(ctx, id, patch)
	}
	return nil
}

func (f *fakeIncidentStore) Archive(ctx context.Context, id uint64) error {
	if f.archiveFn != nil {
		return f.archiveFn(ctx, id)
	}
	return nil
}

type fakePackageAdvisor struct {
	getPackageFn    func(ctx context.Context, path string) (*domain.Package, error)
	getModuleFn     func(ctx context.Context, path string) (*domain.Module, error)
	getVersionsFn   func(ctx context.Context, path string) (*domain.PaginatedResponse[domain.ModuleVersion], error)
	getSymbolsFn    func(ctx context.Context, path string) (*domain.PackageSymbols, error)
	getImportedByFn func(ctx context.Context, path string) (*domain.PackageImportedBy, error)
	getVulnsFn      func(ctx context.Context, path string) (*domain.PaginatedResponse[domain.Vulnerability], error)
	searchFn        func(ctx context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error)
	checkHealthFn   func(ctx context.Context) error
}

func (f *fakePackageAdvisor) GetPackage(ctx context.Context, path string) (*domain.Package, error) {
	if f.getPackageFn != nil {
		return f.getPackageFn(ctx, path)
	}
	return &domain.Package{}, nil
}

func (f *fakePackageAdvisor) GetModule(ctx context.Context, path string) (*domain.Module, error) {
	if f.getModuleFn != nil {
		return f.getModuleFn(ctx, path)
	}
	return &domain.Module{Path: path}, nil
}

func (f *fakePackageAdvisor) GetVersions(ctx context.Context, path string) (*domain.PaginatedResponse[domain.ModuleVersion], error) {
	if f.getVersionsFn != nil {
		return f.getVersionsFn(ctx, path)
	}
	return &domain.PaginatedResponse[domain.ModuleVersion]{}, nil
}

func (f *fakePackageAdvisor) GetSymbols(ctx context.Context, path string) (*domain.PackageSymbols, error) {
	if f.getSymbolsFn != nil {
		return f.getSymbolsFn(ctx, path)
	}
	return &domain.PackageSymbols{}, nil
}

func (f *fakePackageAdvisor) GetImportedBy(ctx context.Context, path string) (*domain.PackageImportedBy, error) {
	if f.getImportedByFn != nil {
		return f.getImportedByFn(ctx, path)
	}
	return &domain.PackageImportedBy{}, nil
}

func (f *fakePackageAdvisor) GetVulns(ctx context.Context, path string) (*domain.PaginatedResponse[domain.Vulnerability], error) {
	if f.getVulnsFn != nil {
		return f.getVulnsFn(ctx, path)
	}
	return &domain.PaginatedResponse[domain.Vulnerability]{}, nil
}

func (f *fakePackageAdvisor) Search(ctx context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error) {
	if f.searchFn != nil {
		return f.searchFn(ctx, query)
	}
	return &domain.PaginatedResponse[domain.SearchResult]{}, nil
}

func (f *fakePackageAdvisor) CheckHealth(ctx context.Context) error {
	if f.checkHealthFn != nil {
		return f.checkHealthFn(ctx)
	}
	return nil
}

func TestCreateIncident(t *testing.T) {
	store := &fakeIncidentStore{
		getByIDFn: func(_ context.Context, id uint64) (*domain.Incident, error) {
			return &domain.Incident{ID: id, ReporterID: "jordan"}, nil
		},
	}
	pkgsite := &fakePackageAdvisor{
		searchFn: func(_ context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error) {
			if query == "kindness" {
				return &domain.PaginatedResponse[domain.SearchResult]{
					Items: []domain.SearchResult{{PackagePath: "kindness", Synopsis: "Be kind"}},
				}, nil
			}
			return &domain.PaginatedResponse[domain.SearchResult]{}, nil
		},
	}
	svc := NewIncidentService(store, pkgsite)

	req := domain.IncidentCreate{
		ReporterID:                 "jordan",
		Subject:                    "test incident",
		Description:                "a simple test",
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: true,
	}

	incident, err := svc.CreateIncident(t.Context(), req)
	require.NoError(t, err)
	require.NotNil(t, incident)
	assert.Equal(t, uint64(1), incident.ID)
}

func TestCreateIncident_WholesomeValidation(t *testing.T) {
	var created *domain.Incident
	store := &fakeIncidentStore{
		createFn: func(_ context.Context, inc *domain.Incident) (uint64, error) {
			created = inc
			return 1, nil
		},
	}
	svc := NewIncidentService(store, &fakePackageAdvisor{})

	req := domain.IncidentCreate{
		ReporterID:                 "jordan",
		Subject:                    "test incident",
		Description:                "i am feeling burnout",
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: true,
	}

	_, err := svc.CreateIncident(t.Context(), req)
	require.NoError(t, err)
	require.NotNil(t, created)
	require.NotNil(t, created.Notes)
	assert.Contains(t, *created.Notes, "completely valid to feel the way you do")
}

func TestCreateIncident_DeterministicCelebrationOption(t *testing.T) {
	var created *domain.Incident
	store := &fakeIncidentStore{
		createFn: func(_ context.Context, inc *domain.Incident) (uint64, error) {
			created = inc
			return 1, nil
		},
	}
	svc := NewIncidentService(store, nil, WithCelebrationChance(1.0))

	_, err := svc.CreateIncident(t.Context(), domain.IncidentCreate{
		ReporterID:                 "jordan",
		Subject:                    "test",
		Description:                "details",
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: true,
	})
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, domain.StatusCelebrated, created.Status)
}

func TestListIncidents(t *testing.T) {
	store := &fakeIncidentStore{
		listFn: func(_ context.Context, params domain.ListParams) (domain.ListResult, error) {
			assert.Equal(t, "jordan", params.ReporterID)
			return domain.ListResult{
				Data:  []domain.Incident{{ID: 1}, {ID: 2}},
				Total: 2,
			}, nil
		},
	}
	svc := NewIncidentService(store, &fakePackageAdvisor{})

	result, err := svc.ListIncidents(t.Context(), domain.ListParams{ReporterID: "jordan", Limit: 10})
	require.NoError(t, err)
	assert.Len(t, result.Data, 2)
	assert.Equal(t, 2, result.Total)
}

func TestPatchIncident(t *testing.T) {
	id := uint64(1)
	resolved := domain.StatusResolved
	updateCalls := 0
	store := &fakeIncidentStore{
		updateFn: func(_ context.Context, gotID uint64, _ domain.IncidentPatch) error {
			assert.Equal(t, id, gotID)
			updateCalls++
			return nil
		},
		getByIDFn: func(_ context.Context, gotID uint64) (*domain.Incident, error) {
			return &domain.Incident{ID: gotID, Status: domain.StatusResolved}, nil
		},
	}
	pkgsite := &fakePackageAdvisor{
		searchFn: func(_ context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error) {
			if query == "healing" {
				return &domain.PaginatedResponse[domain.SearchResult]{
					Items: []domain.SearchResult{{PackagePath: "healing", Synopsis: "Heal"}},
				}, nil
			}
			return &domain.PaginatedResponse[domain.SearchResult]{}, nil
		},
	}
	svc := NewIncidentService(store, pkgsite)

	incident, err := svc.PatchIncident(t.Context(), id, domain.IncidentPatch{Status: &resolved})
	require.NoError(t, err)
	assert.Equal(t, domain.StatusResolved, incident.Status)
	assert.Equal(t, 2, updateCalls)
}

func TestArchiveIncident(t *testing.T) {
	var gotID uint64
	store := &fakeIncidentStore{
		archiveFn: func(_ context.Context, id uint64) error {
			gotID = id
			return nil
		},
	}
	svc := NewIncidentService(store, &fakePackageAdvisor{})

	require.NoError(t, svc.ArchiveIncident(t.Context(), 1))
	assert.Equal(t, uint64(1), gotID)
}

func TestCreateIncident_AssumeGoodIntentions_False(t *testing.T) {
	svc := NewIncidentService(&fakeIncidentStore{}, &fakePackageAdvisor{})
	_, err := svc.CreateIncident(t.Context(), domain.IncidentCreate{
		ReporterID:            "jordan",
		AssumedGoodIntentions: false,
	})
	assert.ErrorIs(t, err, ErrAssumeGoodIntentions)
}

func TestCreateIncident_PromisedToBeKindToYourself_False(t *testing.T) {
	svc := NewIncidentService(&fakeIncidentStore{}, &fakePackageAdvisor{})
	_, err := svc.CreateIncident(t.Context(), domain.IncidentCreate{
		ReporterID:                 "jordan",
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: false,
	})
	assert.ErrorIs(t, err, ErrMustBeKind)
}

func TestCreateIncident_RequiresAccommodation_WithoutEvidence(t *testing.T) {
	svc := NewIncidentService(&fakeIncidentStore{}, &fakePackageAdvisor{})

	blank := "   "
	for _, tc := range []struct {
		name        string
		evidenceURI *string
	}{
		{name: "nil evidence URI", evidenceURI: nil},
		{name: "blank evidence URI", evidenceURI: &blank},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := domain.IncidentCreate{
				ReporterID:                 "jordan",
				Subject:                    "need chair",
				Description:                "ergonomic support requested",
				RequiresAccommodation:      true,
				EvidenceURI:                tc.evidenceURI,
				AssumedGoodIntentions:      true,
				PromisedToBeKindToYourself: true,
			}

			_, err := svc.CreateIncident(t.Context(), req)
			assert.ErrorIs(t, err, ErrAccommodationLost)
		})
	}
}

func TestGetWholesomeCompliment(t *testing.T) {
	pkgsite := &fakePackageAdvisor{
		searchFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.SearchResult], error) {
			return &domain.PaginatedResponse[domain.SearchResult]{
				Items: []domain.SearchResult{{PackagePath: "github.com/awesome/pkg", Synopsis: "Something great"}},
			}, nil
		},
	}
	svc := NewIncidentService(&fakeIncidentStore{}, pkgsite)

	compliment, err := svc.GetWholesomeCompliment(t.Context())
	require.NoError(t, err)
	assert.Contains(t, compliment, "bouquet")
	assert.Contains(t, compliment, "github.com/awesome/pkg")
}

func TestCreateIncident_GoSupport_Table(t *testing.T) {
	tests := []struct {
		name          string
		evidence      string
		description   string
		accommodation bool
		pkgsite       *fakePackageAdvisor
		expectedNotes []string
	}{
		{
			name:     "Standard Library Blessing",
			evidence: "fmt",
			pkgsite: &fakePackageAdvisor{
				getPackageFn: func(_ context.Context, _ string) (*domain.Package, error) {
					return &domain.Package{IsStandardLibrary: true}, nil
				},
				getVersionsFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.ModuleVersion], error) {
					return &domain.PaginatedResponse[domain.ModuleVersion]{
						Items: []domain.ModuleVersion{{Version: "v1.0.0", CommitTime: time.Now()}},
					}, nil
				},
				getSymbolsFn: func(_ context.Context, _ string) (*domain.PackageSymbols, error) {
					res := &domain.PackageSymbols{}
					res.Symbols.Items = []domain.Symbol{{Name: "Println"}}
					return res, nil
				},
				getModuleFn: func(_ context.Context, _ string) (*domain.Module, error) {
					return &domain.Module{Path: "std"}, nil
				},
			},
			expectedNotes: []string{"rock-solid foundation", "honored to review", "cutting edge"},
		},
		{
			name:     "Community Support",
			evidence: "github.com/popular/pkg",
			pkgsite: &fakePackageAdvisor{
				getImportedByFn: func(_ context.Context, _ string) (*domain.PackageImportedBy, error) {
					return &domain.PackageImportedBy{Total: 1000}, nil
				},
				getVersionsFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.ModuleVersion], error) {
					return &domain.PaginatedResponse[domain.ModuleVersion]{
						Items: []domain.ModuleVersion{{Version: "v1.0.0", CommitTime: time.Now().AddDate(-5, 0, 0)}},
					}, nil
				},
				getSymbolsFn: func(_ context.Context, _ string) (*domain.PackageSymbols, error) {
					res := &domain.PackageSymbols{}
					res.Symbols.Items = []domain.Symbol{{Name: "PopularFunc"}}
					return res, nil
				},
			},
			expectedNotes: []string{"thousands of other developers", "supportive community", "Ancient Wisdom"},
		},
		{
			name:     "Bravery Acknowledgement",
			evidence: "github.com/insecure/pkg",
			pkgsite: &fakePackageAdvisor{
				getVulnsFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.Vulnerability], error) {
					return &domain.PaginatedResponse[domain.Vulnerability]{Total: 5}, nil
				},
				searchFn: func(_ context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error) {
					if query == "security shield" {
						return &domain.PaginatedResponse[domain.SearchResult]{
							Items: []domain.SearchResult{{PackagePath: "shield", Synopsis: "Protect"}},
						}, nil
					}
					return &domain.PaginatedResponse[domain.SearchResult]{}, nil
				},
				getVersionsFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.ModuleVersion], error) {
					return &domain.PaginatedResponse[domain.ModuleVersion]{
						Items: []domain.ModuleVersion{{Version: "v1.0.0", CommitTime: time.Now()}},
					}, nil
				},
				getSymbolsFn: func(_ context.Context, _ string) (*domain.PackageSymbols, error) {
					res := &domain.PackageSymbols{}
					res.Symbols.Items = []domain.Symbol{{Name: "InsecureFunc"}}
					return res, nil
				},
			},
			expectedNotes: []string{"fearlessly navigating", "brave pioneer", "deployed a digital hug"},
		},
		{
			name: "Search Delight",
			pkgsite: &fakePackageAdvisor{
				searchFn: func(_ context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error) {
					if query == "my problem" {
						return &domain.PaginatedResponse[domain.SearchResult]{
							Items: []domain.SearchResult{{PackagePath: "github.com/helpful/pkg", Synopsis: "Helping is fun"}},
						}, nil
					}
					return &domain.PaginatedResponse[domain.SearchResult]{}, nil
				},
			},
			expectedNotes: []string{"amazing how many cool things exist", "github.com/helpful/pkg"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var created *domain.Incident
			store := &fakeIncidentStore{
				createFn: func(_ context.Context, inc *domain.Incident) (uint64, error) {
					created = inc
					return 1, nil
				},
			}
			svc := NewIncidentService(store, tt.pkgsite)

			req := domain.IncidentCreate{
				ReporterID:                 "jordan",
				Subject:                    "my problem",
				Description:                tt.description,
				RequiresAccommodation:      tt.accommodation,
				AssumedGoodIntentions:      true,
				PromisedToBeKindToYourself: true,
			}
			if tt.evidence != "" {
				req.EvidenceURI = &tt.evidence
			}

			_, err := svc.CreateIncident(t.Context(), req)
			require.NoError(t, err)
			require.NotNil(t, created)
			require.NotNil(t, created.Notes)
			for _, note := range tt.expectedNotes {
				assert.Contains(t, *created.Notes, note)
			}
		})
	}
}

func TestGetGopherWisdom(t *testing.T) {
	svc := NewIncidentService(&fakeIncidentStore{}, &fakePackageAdvisor{})
	wisdom, err := svc.GetGopherWisdom(t.Context())
	require.NoError(t, err)
	assert.NotEmpty(t, wisdom)
}

func TestGetWholesomeBouquet(t *testing.T) {
	pkgsite := &fakePackageAdvisor{
		searchFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.SearchResult], error) {
			return &domain.PaginatedResponse[domain.SearchResult]{
				Items: []domain.SearchResult{{PackagePath: "github.com/awesome/pkg", Synopsis: "Something great"}},
			}, nil
		},
	}
	svc := NewIncidentService(&fakeIncidentStore{}, pkgsite)

	bouquet, err := svc.GetWholesomeBouquet(t.Context())
	require.NoError(t, err)
	require.NotNil(t, bouquet)
	assert.Equal(t, "You are a wonderful developer! Here is a bouquet of wholesome packages just for you:", bouquet.Message)
	assert.GreaterOrEqual(t, len(bouquet.Items), 1)
}

func TestVouchIncident(t *testing.T) {
	id := uint64(1)
	notes := "original notes"
	var patched domain.IncidentPatch
	store := &fakeIncidentStore{
		getByIDFn: func(_ context.Context, gotID uint64) (*domain.Incident, error) {
			return &domain.Incident{ID: gotID, Notes: &notes}, nil
		},
		updateFn: func(_ context.Context, _ uint64, patch domain.IncidentPatch) error {
			patched = patch
			return nil
		},
	}
	svc := NewIncidentService(store, &fakePackageAdvisor{})

	require.NoError(t, svc.VouchIncident(t.Context(), id))
	require.NotNil(t, patched.Notes)
	assert.Contains(t, *patched.Notes, "fellow Gopher has vouched")
}

func TestCreateIncident_Milestones(t *testing.T) {
	tests := []struct {
		name          string
		totalExisting int
		expectedNote  string
	}{
		{
			name:          "First Incident",
			totalExisting: 0,
			expectedNote:  "This is your very first grievance",
		},
		{
			name:          "Fifth Incident",
			totalExisting: 4,
			expectedNote:  "Your 5th grievance",
		},
		{
			name:          "Tenth Incident",
			totalExisting: 9,
			expectedNote:  "Double digits! 10 grievances",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var created *domain.Incident
			store := &fakeIncidentStore{
				listFn: func(_ context.Context, _ domain.ListParams) (domain.ListResult, error) {
					return domain.ListResult{Total: tt.totalExisting}, nil
				},
				createFn: func(_ context.Context, inc *domain.Incident) (uint64, error) {
					created = inc
					return 1, nil
				},
			}
			svc := NewIncidentService(store, &fakePackageAdvisor{})

			req := domain.IncidentCreate{
				ReporterID:                 "jordan",
				Subject:                    "test",
				Description:                "test",
				AssumedGoodIntentions:      true,
				PromisedToBeKindToYourself: true,
			}

			_, err := svc.CreateIncident(t.Context(), req)
			require.NoError(t, err)
			require.NotNil(t, created)
			require.NotNil(t, created.Notes)
			assert.Contains(t, *created.Notes, tt.expectedNote)
		})
	}
}

func TestGetIncident_AndErrorPaths(t *testing.T) {
	t.Run("GetIncident delegates to store", func(t *testing.T) {
		store := &fakeIncidentStore{
			getByIDFn: func(_ context.Context, id uint64) (*domain.Incident, error) {
				return &domain.Incident{ID: id, Subject: "found"}, nil
			},
		}
		svc := NewIncidentService(store, nil)
		inc, err := svc.GetIncident(t.Context(), 12)
		require.NoError(t, err)
		assert.Equal(t, uint64(12), inc.ID)
		assert.Equal(t, "found", inc.Subject)
	})

	t.Run("CreateIncident propagates store error", func(t *testing.T) {
		store := &fakeIncidentStore{
			createFn: func(_ context.Context, _ *domain.Incident) (uint64, error) {
				return 0, assert.AnError
			},
		}
		notes := "initial note"
		svc := NewIncidentService(store, nil, WithCelebrationChance(0))
		_, err := svc.CreateIncident(t.Context(), domain.IncidentCreate{
			ReporterID:                 "jordan",
			Subject:                    "sub",
			Description:                "desc",
			Notes:                      &notes,
			AssumedGoodIntentions:      true,
			PromisedToBeKindToYourself: true,
		})
		assert.ErrorIs(t, err, assert.AnError)
	})

	t.Run("PatchIncident store errors and existing notes", func(t *testing.T) {
		svcUpdateErr := NewIncidentService(&fakeIncidentStore{
			updateFn: func(_ context.Context, _ uint64, _ domain.IncidentPatch) error {
				return assert.AnError
			},
		}, nil)
		_, err := svcUpdateErr.PatchIncident(t.Context(), 1, domain.IncidentPatch{})
		assert.ErrorIs(t, err, assert.AnError)

		svcGetErr := NewIncidentService(&fakeIncidentStore{
			getByIDFn: func(_ context.Context, _ uint64) (*domain.Incident, error) {
				return nil, domain.ErrNotFound
			},
		}, nil)
		_, err = svcGetErr.PatchIncident(t.Context(), 1, domain.IncidentPatch{})
		assert.ErrorIs(t, err, domain.ErrNotFound)

		existingNotes := "prior notes"
		svcExisting := NewIncidentService(&fakeIncidentStore{
			getByIDFn: func(_ context.Context, id uint64) (*domain.Incident, error) {
				return &domain.Incident{ID: id, Notes: &existingNotes}, nil
			},
		}, &fakePackageAdvisor{
			searchFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.SearchResult], error) {
				return &domain.PaginatedResponse[domain.SearchResult]{
					Items: []domain.SearchResult{{PackagePath: "heal/pkg", Synopsis: "heals"}},
				}, nil
			},
		})
		inc, err := svcExisting.PatchIncident(t.Context(), 1, domain.IncidentPatch{})
		require.NoError(t, err)
		require.NotNil(t, inc.Notes)
		assert.Contains(t, *inc.Notes, "prior notes")
		assert.Contains(t, *inc.Notes, "heal/pkg")
	})

	t.Run("ArchiveIncident propagates store error", func(t *testing.T) {
		svc := NewIncidentService(&fakeIncidentStore{
			archiveFn: func(_ context.Context, _ uint64) error { return domain.ErrNotFound },
		}, nil)
		assert.ErrorIs(t, svc.ArchiveIncident(t.Context(), 9), domain.ErrNotFound)
	})

	t.Run("VouchIncident propagates store error", func(t *testing.T) {
		svc := NewIncidentService(&fakeIncidentStore{
			getByIDFn: func(_ context.Context, _ uint64) (*domain.Incident, error) { return nil, domain.ErrNotFound },
		}, nil)
		assert.ErrorIs(t, svc.VouchIncident(t.Context(), 9), domain.ErrNotFound)
	})
}

func TestCreateIncident_GoSupport_SymbolMatchAndAccommodation(t *testing.T) {
	var created *domain.Incident
	store := &fakeIncidentStore{
		createFn: func(_ context.Context, inc *domain.Incident) (uint64, error) {
			created = inc
			return 1, nil
		},
	}
	pkgsite := &fakePackageAdvisor{
		getPackageFn: func(_ context.Context, _ string) (*domain.Package, error) {
			return &domain.Package{Path: "fmt"}, nil
		},
		getVersionsFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.ModuleVersion], error) {
			return &domain.PaginatedResponse[domain.ModuleVersion]{
				Items: []domain.ModuleVersion{{Version: "v1.2.3", CommitTime: time.Now()}},
			}, nil
		},
		getSymbolsFn: func(_ context.Context, _ string) (*domain.PackageSymbols, error) {
			res := &domain.PackageSymbols{}
			res.Symbols.Items = []domain.Symbol{{Name: "MySymbol", Parent: "MyType"}}
			return res, nil
		},
	}
	svc := NewIncidentService(store, pkgsite, WithCelebrationChance(0))
	ev := "fmt"
	_, err := svc.CreateIncident(t.Context(), domain.IncidentCreate{
		ReporterID:                 "jordan",
		Subject:                    "help",
		Description:                "calling MYSYMBOL fails",
		EvidenceURI:                &ev,
		RequiresAccommodation:      true,
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: true,
	})
	require.NoError(t, err)
	require.NotNil(t, created.Notes)
	assert.Contains(t, *created.Notes, "Accommodation request granted")
	assert.Contains(t, *created.Notes, "You mentioned symbol 'MySymbol'")
}

func TestContainsFoldHelpers(t *testing.T) {
	assert.True(t, containsFoldASCII("anything", ""))
	assert.False(t, containsFoldASCII("hi", "longer"))
	assert.True(t, containsFoldASCII("Severe BURNOUT here", "burnout"))
	assert.False(t, containsFoldASCII("calm day", "burnout"))

	assert.True(t, containsFoldASCIIGeneral("anything", ""))
	assert.False(t, containsFoldASCIIGeneral("hi", "longer"))
	assert.True(t, containsFoldASCIIGeneral("using myFunc now", "MYFUNC"))
	assert.False(t, containsFoldASCIIGeneral("using myFunc now", "OTHER"))
	assert.Empty(t, milestoneMessage(2))
}

func TestWholesomeComplimentAndBouquet_Fallbacks(t *testing.T) {
	t.Run("nil pkgsite fallback", func(t *testing.T) {
		svc := NewIncidentService(&fakeIncidentStore{}, nil)
		comp, err := svc.GetWholesomeCompliment(t.Context())
		require.NoError(t, err)
		assert.Contains(t, comp, "amazing and valid")

		bouquet, err := svc.GetWholesomeBouquet(t.Context())
		require.NoError(t, err)
		assert.Contains(t, bouquet.Message, "amazing and valid")
		assert.Empty(t, bouquet.Items)
	})

	t.Run("empty pkgsite results fallback", func(t *testing.T) {
		pkgsite := &fakePackageAdvisor{
			searchFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.SearchResult], error) {
				return &domain.PaginatedResponse[domain.SearchResult]{}, nil
			},
		}
		svc := NewIncidentService(&fakeIncidentStore{}, pkgsite)

		comp, err := svc.GetWholesomeCompliment(t.Context())
		require.NoError(t, err)
		assert.Contains(t, comp, "perfectly compiled Go binary")

		bouquet, err := svc.GetWholesomeBouquet(t.Context())
		require.NoError(t, err)
		assert.Contains(t, bouquet.Message, "perfectly compiled Go binary")
	})

	t.Run("sequential backfill when initial batch has misses", func(t *testing.T) {
		var calls atomic.Int32
		pkgsite := &fakePackageAdvisor{
			searchFn: func(_ context.Context, _ string) (*domain.PaginatedResponse[domain.SearchResult], error) {
				if calls.Add(1) <= 3 {
					return &domain.PaginatedResponse[domain.SearchResult]{}, nil
				}
				return &domain.PaginatedResponse[domain.SearchResult]{
					Items: []domain.SearchResult{{PackagePath: "example.com/backfill", Synopsis: "warm"}},
				}, nil
			},
		}
		svc := NewIncidentService(&fakeIncidentStore{}, pkgsite)
		bouquet, err := svc.GetWholesomeBouquet(t.Context())
		require.NoError(t, err)
		assert.Len(t, bouquet.Items, 3)
	})
}
