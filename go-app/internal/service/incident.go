package service

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var (
	ErrAssumeGoodIntentions = errors.New("you must assume good intentions to submit a grievance; we believe in your capacity for empathy and kindness")
	ErrAccommodationLost    = errors.New("your accommodation request was briefly misplaced but we've found it! please have some chamomile tea while we process it with love")
	ErrMustBeKind           = errors.New("you must promise to be kind to yourself to submit a grievance; your well-being is our top priority")
)

var (
	validationTriggers = []string{"pain", "tired", "exhausted", "burnout", "unfair", "ignored", "slow", "struggle"}
	bouquetKeywords    = []string{"awesome", "magic", "fun", "hug", "kindness", "gentle", "sparkle", "rainbow", "unicorn", "love", "peace", "harmony", "zen", "stability"}
)

// IncidentStore is the consumer-defined persistence contract required by IncidentService.
type IncidentStore interface {
	Create(ctx context.Context, inc *domain.Incident) (uint64, error)
	GetByID(ctx context.Context, id uint64) (*domain.Incident, error)
	List(ctx context.Context, params domain.ListParams) (domain.ListResult, error)
	Update(ctx context.Context, id uint64, patch domain.IncidentPatch) error
	Archive(ctx context.Context, id uint64) error
}

// PackageAdvisor is the consumer-defined pkg.go.dev contract required by IncidentService.
type PackageAdvisor interface {
	GetPackage(ctx context.Context, path string) (*domain.Package, error)
	GetModule(ctx context.Context, path string) (*domain.Module, error)
	GetVersions(ctx context.Context, path string) (*domain.PaginatedResponse[domain.ModuleVersion], error)
	GetSymbols(ctx context.Context, path string) (*domain.PackageSymbols, error)
	GetImportedBy(ctx context.Context, path string) (*domain.PackageImportedBy, error)
	GetVulns(ctx context.Context, path string) (*domain.PaginatedResponse[domain.Vulnerability], error)
	Search(ctx context.Context, query string) (*domain.PaginatedResponse[domain.SearchResult], error)
	CheckHealth(ctx context.Context) error
}

// IncidentOption configures an IncidentService.
type IncidentOption func(*IncidentService)

// WithMeter overrides the OpenTelemetry meter used for service counters.
func WithMeter(m metric.Meter) IncidentOption {
	return func(s *IncidentService) {
		if m != nil {
			s.meter = m
		}
	}
}

// WithCelebrationChance overrides the probability [0, 1] of upgrading a grievance to celebrated.
func WithCelebrationChance(p float32) IncidentOption {
	return func(s *IncidentService) {
		s.celebrationChance = p
	}
}

// IncidentService implements grievance workflows, wholesome notes, and pkg.go.dev support.
type IncidentService struct {
	store             IncidentStore
	pkgsite           PackageAdvisor
	meter             metric.Meter
	celebrationChance float32

	wholesomeNotesCounter metric.Int64Counter
	gopherWisdomCounter   metric.Int64Counter
	gdprErasuresCounter   metric.Int64Counter
}

// NewIncidentService returns a concrete IncidentService wired with OTel counters.
func NewIncidentService(store IncidentStore, pkgsite PackageAdvisor, opts ...IncidentOption) *IncidentService {
	s := &IncidentService{
		store:             store,
		pkgsite:           pkgsite,
		meter:             telemetry.Meter,
		celebrationChance: 0.25,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}

	s.wholesomeNotesCounter, _ = s.meter.Int64Counter("wholesome_notes_total",
		metric.WithDescription("Total number of wholesome notes generated"),
	)
	s.gopherWisdomCounter, _ = s.meter.Int64Counter("gopher_wisdom_total",
		metric.WithDescription("Total number of gopher wisdom tips shared"),
	)
	s.gdprErasuresCounter, _ = s.meter.Int64Counter("gdpr_erasures_total",
		metric.WithDescription("Total number of GDPR right-to-be-forgotten tombstone erasures"),
	)

	return s
}

func appendSystemNoteTo(b *strings.Builder, format string, args ...any) {
	b.WriteString("\n\nSYSTEM AUTOMATED NOTE: ")
	if len(args) == 0 {
		b.WriteString(format)
		return
	}
	fmt.Fprintf(b, format, args...)
}

func appendSystemNote(base, format string, args ...any) string {
	var b strings.Builder
	b.Grow(len(base) + len(format) + 128)
	b.WriteString(base)
	appendSystemNoteTo(&b, format, args...)
	return b.String()
}

func (s *IncidentService) CreateIncident(ctx context.Context, req domain.IncidentCreate) (*domain.Incident, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "IncidentService.CreateIncident")
	defer span.End()
	span.SetAttributes(attribute.String("reporter_id", req.ReporterID))

	if !req.AssumedGoodIntentions {
		return nil, ErrAssumeGoodIntentions
	}
	if !req.PromisedToBeKindToYourself {
		return nil, ErrMustBeKind
	}
	if req.RequiresAccommodation && (req.EvidenceURI == nil || strings.TrimSpace(*req.EvidenceURI) == "") {
		return nil, ErrAccommodationLost
	}

	var notesBuf strings.Builder
	notesBuf.Grow(512)
	if req.Notes != nil {
		notesBuf.WriteString(*req.Notes)
	}

	var (
		kindnessSearch *domain.PaginatedResponse[domain.SearchResult]
		kindnessErr    error
		listResult     domain.ListResult
		listErr        error
		wg             sync.WaitGroup
	)

	if s.pkgsite != nil {
		wg.Go(func() {
			kindnessSearch, kindnessErr = s.pkgsite.Search(ctx, "kindness")
		})
	}

	wg.Go(func() {
		listResult, listErr = s.store.List(ctx, domain.ListParams{ReporterID: req.ReporterID})
	})

	wg.Wait()

	if kindnessErr == nil && kindnessSearch != nil && len(kindnessSearch.Items) > 0 {
		bestMatch := kindnessSearch.Items[0]
		appendSystemNoteTo(&notesBuf, "Because you promised to be kind to yourself, we wanted you to know that the '%s' package exists (Synopsis: %s). Be like '%s' today.", bestMatch.PackagePath, bestMatch.Synopsis, bestMatch.PackagePath)
	}

	if containsTrigger(req.Description) {
		appendSystemNoteTo(&notesBuf, "It is completely valid to feel the way you do! Your feelings are important. Please take a 15-minute break if you can. Your mental health is more important than any code.")
		s.wholesomeNotesCounter.Add(ctx, 1)
	}

	wisdom, _ := s.GetGopherWisdom(ctx)
	appendSystemNoteTo(&notesBuf, "Gopher Wisdom for you: %s", wisdom)
	s.gopherWisdomCounter.Add(ctx, 1)

	if listErr == nil {
		if milestoneNote := milestoneMessage(listResult.Total + 1); milestoneNote != "" {
			appendSystemNoteTo(&notesBuf, "MILESTONE REACHED! %s", milestoneNote)
		}
	}

	if req.Category == "" {
		req.Category = "unspecified"
	}
	if req.Severity == 0 {
		req.Severity = 1
	}

	status := domain.StatusReported
	if rand.Float32() < s.celebrationChance {
		status = domain.StatusCelebrated
		appendSystemNoteTo(&notesBuf, "Your grievance was so well-articulated that we are upgrading it to a CELEBRATION! 🎉 Have a cookie (metaphorically or literally, you deserve it).")
	}

	if s.pkgsite != nil {
		s.applyGoSupport(ctx, req, &notesBuf)
	}

	finalNotes := notesBuf.String()
	inc := &domain.Incident{
		ReporterID:            req.ReporterID,
		OccurredAt:            req.OccurredAt,
		Subject:               req.Subject,
		Category:              req.Category,
		Severity:              req.Severity,
		Description:           req.Description,
		EvidenceURI:           req.EvidenceURI,
		Notes:                 &finalNotes,
		RequiresAccommodation: req.RequiresAccommodation,
		Status:                status,
	}

	id, err := s.store.Create(ctx, inc)
	if err != nil {
		return nil, err
	}

	return s.store.GetByID(ctx, id)
}

func containsFoldASCII(s, substr string) bool {
	n := len(substr)
	if n == 0 {
		return true
	}
	if n > len(s) {
		return false
	}
	first := substr[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			sc := s[i+j]
			if sc >= 'A' && sc <= 'Z' {
				sc += 'a' - 'A'
			}
			if sc != substr[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func containsFoldASCIIGeneral(s, substr string) bool {
	n := len(substr)
	if n == 0 {
		return true
	}
	if n > len(s) {
		return false
	}
	first := substr[0]
	if first >= 'A' && first <= 'Z' {
		first += 'a' - 'A'
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			sc := s[i+j]
			if sc >= 'A' && sc <= 'Z' {
				sc += 'a' - 'A'
			}
			nc := substr[j]
			if nc >= 'A' && nc <= 'Z' {
				nc += 'a' - 'A'
			}
			if sc != nc {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}
func containsTrigger(description string) bool {
	for _, trigger := range validationTriggers {
		if containsFoldASCII(description, trigger) {
			return true
		}
	}
	return false
}

func milestoneMessage(count int) string {
	switch count {
	case 1:
		return "This is your very first grievance! Welcome to the journey of self-expression and healing."
	case 5:
		return "Your 5th grievance! You are becoming a master of acknowledging your feelings."
	case 10:
		return "Double digits! 10 grievances. Your commitment to transparency is truly inspiring."
	default:
		return ""
	}
}

func (s *IncidentService) applyGoSupport(ctx context.Context, req domain.IncidentCreate, notes *strings.Builder) {
	var (
		subjectSearch *domain.PaginatedResponse[domain.SearchResult]
		subjectErr    error
		pkg           *domain.Package
		pkgErr        error
		wg            sync.WaitGroup
	)

	wg.Go(func() {
		subjectSearch, subjectErr = s.pkgsite.Search(ctx, req.Subject)
	})

	if req.EvidenceURI != nil {
		pkgPath := *req.EvidenceURI
		wg.Go(func() {
			pkg, pkgErr = s.pkgsite.GetPackage(ctx, pkgPath)
		})
	}

	wg.Wait()

	if req.EvidenceURI != nil && pkgErr == nil && pkg != nil {
		pkgPath := *req.EvidenceURI
		if pkg.IsStandardLibrary {
			appendSystemNoteTo(notes, "You mentioned the Go Standard Library! You're building on a rock-solid foundation, just like your own potential! We are honored to review this.")
		}

		var (
			imp         *domain.PackageImportedBy
			impErr      error
			vulns       *domain.PaginatedResponse[domain.Vulnerability]
			vulnsErr    error
			versions    *domain.PaginatedResponse[domain.ModuleVersion]
			versionsErr error
			symbols     *domain.PackageSymbols
			symbolsErr  error
			mod         *domain.Module
			modErr      error
			evWg        sync.WaitGroup
		)

		evWg.Go(func() { imp, impErr = s.pkgsite.GetImportedBy(ctx, pkgPath) })
		evWg.Go(func() { vulns, vulnsErr = s.pkgsite.GetVulns(ctx, pkgPath) })
		evWg.Go(func() { versions, versionsErr = s.pkgsite.GetVersions(ctx, pkgPath) })
		evWg.Go(func() { symbols, symbolsErr = s.pkgsite.GetSymbols(ctx, pkgPath) })
		evWg.Go(func() { mod, modErr = s.pkgsite.GetModule(ctx, pkgPath) })
		evWg.Wait()

		if impErr == nil && imp != nil && imp.Total > 500 {
			appendSystemNoteTo(notes, "This package is imported by %d others. That means thousands of other developers are probably navigating the same challenges! You're part of a massive, supportive community!", imp.Total)
		}

		if vulnsErr == nil && vulns != nil && vulns.Total > 0 {
			appendSystemNoteTo(notes, "A vulnerability was found in a dependency (%d total). You are fearlessly navigating the wild west of open source! Stay safe out there, brave pioneer!", vulns.Total)

			if shieldSearch, err := s.pkgsite.Search(ctx, "security shield"); err == nil && len(shieldSearch.Items) > 0 {
				shield := shieldSearch.Items[0]
				appendSystemNoteTo(notes, "We've deployed a digital hug to protect you! We also found the '%s' package (Synopsis: %s). It sounds very secure, just like our belief in you!", shield.PackagePath, shield.Synopsis)
			}
		}

		if versionsErr == nil && versions != nil && len(versions.Items) > 0 {
			latest := versions.Items[0]
			if req.RequiresAccommodation {
				appendSystemNoteTo(notes, "Accommodation request granted with a smile! We've noted that you're using version %s. We'll do our best to help you shine on this version and beyond.", latest.Version)
			}

			yearsOld := time.Since(latest.CommitTime).Hours() / 24 / 365
			if yearsOld > 2 {
				appendSystemNoteTo(notes, "You are using a version from %s. This is 'Ancient Wisdom'! Thank you for preserving the sacred traditions of the Gophers. You are a true historian of code!", latest.CommitTime.Format("January 2006"))
			} else {
				appendSystemNoteTo(notes, "You're on the cutting edge! Your brilliance is shining so bright we need sunglasses to read your grievance! 😎")
			}
		}

		if symbolsErr == nil && symbols != nil && len(symbols.Symbols.Items) > 0 {
			matched := false
			for _, sym := range symbols.Symbols.Items {
				if containsFoldASCIIGeneral(req.Description, sym.Name) {
					appendSystemNoteTo(notes, "You mentioned symbol '%s'. Its parent structure '%s' provides a great home for it, and we're so glad you're here too!", sym.Name, sym.Parent)
					matched = true
					break
				}
			}

			if !matched {
				lucky := symbols.Symbols.Items[rand.IntN(len(symbols.Symbols.Items))]
				appendSystemNoteTo(notes, "Since you didn't mention a specific symbol, we've assigned you '%s' as your Lucky Symbol of the Day! It's described as: %s. May it bring you many successful compilations!", lucky.Name, lucky.Synopsis)
			}
		}

		if modErr == nil && mod != nil {
			appendSystemNoteTo(notes, "Your evidence points to the module %s! A module is a collection of related packages, just like you are a beautiful collection of wonderful qualities!", mod.Path)
		}
	}

	if subjectErr == nil && subjectSearch != nil && len(subjectSearch.Items) > 0 {
		bestMatch := subjectSearch.Items[0]
		appendSystemNoteTo(notes, "You thought you were searching for '%s', but what you really needed was '%s' (Synopsis: %s). Sometimes the universe knows what we need better than we do! Isn't it amazing how many cool things exist? Just like you!", req.Subject, bestMatch.PackagePath, bestMatch.Synopsis)
	}
}

func (s *IncidentService) GetIncident(ctx context.Context, id uint64) (*domain.Incident, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "IncidentService.GetIncident")
	defer span.End()
	span.SetAttributes(attribute.Int64("incident_id", int64(id)))

	return s.store.GetByID(ctx, id)
}

func (s *IncidentService) ListIncidents(ctx context.Context, params domain.ListParams) (domain.ListResult, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "IncidentService.ListIncidents")
	defer span.End()
	span.SetAttributes(attribute.String("reporter_id", params.ReporterID))

	return s.store.List(ctx, params)
}

func (s *IncidentService) PatchIncident(ctx context.Context, id uint64, patch domain.IncidentPatch) (*domain.Incident, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "IncidentService.PatchIncident")
	defer span.End()
	span.SetAttributes(attribute.Int64("incident_id", int64(id)))

	var (
		healingSearch *domain.PaginatedResponse[domain.SearchResult]
		healingErr    error
		wg            sync.WaitGroup
	)
	if s.pkgsite != nil {
		wg.Go(func() {
			healingSearch, healingErr = s.pkgsite.Search(ctx, "healing")
		})
	}

	if err := s.store.Update(ctx, id, patch); err != nil {
		wg.Wait()
		return nil, err
	}

	inc, err := s.store.GetByID(ctx, id)
	if err != nil {
		wg.Wait()
		return nil, err
	}

	wg.Wait()
	if s.pkgsite != nil && healingErr == nil && healingSearch != nil && len(healingSearch.Items) > 0 {
		bestMatch := healingSearch.Items[0]
		currentNotes := ""
		if inc.Notes != nil {
			currentNotes = *inc.Notes
		}
		finalNotes := appendSystemNote(currentNotes, "You just patched this grievance! Patching is a form of healing. As a reward, we found the '%s' package (Synopsis: %s). May your bugs be few and your joy be boundless!", bestMatch.PackagePath, bestMatch.Synopsis)
		inc.Notes = &finalNotes
		_ = s.store.Update(ctx, id, domain.IncidentPatch{Notes: &finalNotes})
	}

	return inc, nil
}

func (s *IncidentService) ArchiveIncident(ctx context.Context, id uint64) error {
	ctx, span := telemetry.Tracer.Start(ctx, "IncidentService.ArchiveIncident")
	defer span.End()
	span.SetAttributes(attribute.Int64("incident_id", int64(id)))

	if err := s.store.Archive(ctx, id); err != nil {
		return err
	}
	s.gdprErasuresCounter.Add(ctx, 1)
	return nil
}

func (s *IncidentService) sampleBouquetItems(ctx context.Context) []domain.BouquetItem {
	keywords := slices.Clone(bouquetKeywords)
	rand.Shuffle(len(keywords), func(i, j int) { keywords[i], keywords[j] = keywords[j], keywords[i] })

	const targetCount = 3
	batch := keywords[:min(len(keywords), targetCount)]

	results := make([]*domain.BouquetItem, len(batch))
	var wg sync.WaitGroup
	for i, keyword := range batch {
		wg.Go(func() {
			search, err := s.pkgsite.Search(ctx, keyword)
			if err == nil && len(search.Items) > 0 {
				bestMatch := search.Items[rand.IntN(min(len(search.Items), 5))]
				results[i] = &domain.BouquetItem{
					PackagePath: bestMatch.PackagePath,
					Synopsis:    bestMatch.Synopsis,
				}
			}
		})
	}
	wg.Wait()

	items := make([]domain.BouquetItem, 0, targetCount)
	for _, item := range results {
		if item != nil {
			items = append(items, *item)
		}
	}

	for _, kw := range keywords[len(batch):] {
		if len(items) >= targetCount {
			break
		}
		search, err := s.pkgsite.Search(ctx, kw)
		if err == nil && len(search.Items) > 0 {
			bestMatch := search.Items[rand.IntN(min(len(search.Items), 5))]
			items = append(items, domain.BouquetItem{
				PackagePath: bestMatch.PackagePath,
				Synopsis:    bestMatch.Synopsis,
			})
		}
	}
	return items
}

func (s *IncidentService) GetWholesomeCompliment(ctx context.Context) (string, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "IncidentService.GetWholesomeCompliment")
	defer span.End()

	if s.pkgsite == nil {
		return "You are amazing and valid!", nil
	}

	items := s.sampleBouquetItems(ctx)
	if len(items) == 0 {
		return "You are as special as a perfectly compiled Go binary!", nil
	}

	var b strings.Builder
	b.WriteString("You are a wonderful developer! Here is a bouquet of wholesome packages just for you:\n")
	for _, item := range items {
		fmt.Fprintf(&b, "- '%s': %s\n", item.PackagePath, item.Synopsis)
	}
	b.WriteString("We're so incredibly glad you're here in the Go community! Keep being you!")
	return b.String(), nil
}

func (s *IncidentService) GetWholesomeBouquet(ctx context.Context) (*domain.WholesomeBouquet, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "IncidentService.GetWholesomeBouquet")
	defer span.End()

	if s.pkgsite == nil {
		return &domain.WholesomeBouquet{
			Message: "You are amazing and valid!",
		}, nil
	}

	items := s.sampleBouquetItems(ctx)
	message := "You are a wonderful developer! Here is a bouquet of wholesome packages just for you:"
	if len(items) == 0 {
		message = "You are as special as a perfectly compiled Go binary!"
	}

	return &domain.WholesomeBouquet{
		Message: message,
		Items:   items,
	}, nil
}

func (s *IncidentService) VouchIncident(ctx context.Context, id uint64) error {
	ctx, span := telemetry.Tracer.Start(ctx, "IncidentService.VouchIncident")
	defer span.End()
	span.SetAttributes(attribute.Int64("incident_id", int64(id)))

	inc, err := s.store.GetByID(ctx, id)
	if err != nil {
		return err
	}

	currentNotes := ""
	if inc.Notes != nil {
		currentNotes = *inc.Notes
	}

	finalNotes := appendSystemNote(currentNotes, "A fellow Gopher has vouched for this grievance! We believe you and we stand with you in this challenge. You are not alone.")
	return s.store.Update(ctx, id, domain.IncidentPatch{Notes: &finalNotes})
}

func (s *IncidentService) CheckHealth(ctx context.Context) map[string]string {
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var (
		dbStatus      string
		pkgsiteStatus string
		wg            sync.WaitGroup
	)

	wg.Go(func() {
		if _, err := s.store.List(checkCtx, domain.ListParams{Limit: 1}); err != nil {
			dbStatus = "unhealthy: " + err.Error()
		} else {
			dbStatus = "healthy"
		}
	})

	if s.pkgsite != nil {
		wg.Go(func() {
			if err := s.pkgsite.CheckHealth(checkCtx); err != nil {
				pkgsiteStatus = "unhealthy: " + err.Error()
			} else {
				pkgsiteStatus = "healthy"
			}
		})
	}

	wg.Wait()

	status := map[string]string{"database": dbStatus}
	if s.pkgsite != nil {
		status["pkgsite"] = pkgsiteStatus
	}
	return status
}
