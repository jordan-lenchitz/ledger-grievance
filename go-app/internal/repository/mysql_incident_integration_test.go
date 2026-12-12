package repository

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	mysqlmigrate "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/migrations"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/mariadb"
)

func TestMySQLIncidentRepository_Integration(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := t.Context()

	mariadbContainer, err := mariadb.Run(ctx,
		"mariadb:11.4",
		mariadb.WithDatabase("grievance_ledger"),
		mariadb.WithUsername("ledger"),
		mariadb.WithPassword("ledgerpass"),
	)
	require.NoError(t, err)

	defer func() {
		if err := mariadbContainer.Terminate(ctx); err != nil {
			t.Fatalf("failed to terminate container: %s", err)
		}
	}()

	connStr, err := mariadbContainer.ConnectionString(ctx)
	require.NoError(t, err)

	if !strings.Contains(connStr, "?") {
		connStr += "?parseTime=true&multiStatements=true"
	} else {
		connStr += "&parseTime=true&multiStatements=true"
	}

	db, err := sql.Open("mysql", connStr)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	driver, err := mysqlmigrate.WithInstance(db, &mysqlmigrate.Config{})
	require.NoError(t, err)

	source, err := iofs.New(migrations.FS, ".")
	require.NoError(t, err)

	m, err := migrate.NewWithInstance("iofs", source, "mysql", driver)
	require.NoError(t, err)

	t.Run("Migrations Up Down Up Idempotency", func(t *testing.T) {
		require.NoError(t, m.Up())

		version, dirty, err := m.Version()
		require.NoError(t, err)
		assert.Equal(t, uint(3), version)
		assert.False(t, dirty)

		// Second Up should report ErrNoChange (idempotent).
		assert.ErrorIs(t, m.Up(), migrate.ErrNoChange)

		// Down should cleanly revert all migrations.
		require.NoError(t, m.Down())

		var tableCount int
		err = db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = 'incidents'`,
		).Scan(&tableCount)
		require.NoError(t, err)
		assert.Equal(t, 0, tableCount, "incidents table should be removed after Down()")

		// Re-applying Up should cleanly restore latest schema.
		require.NoError(t, m.Up())
		version, dirty, err = m.Version()
		require.NoError(t, err)
		assert.Equal(t, uint(3), version)
		assert.False(t, dirty)
	})

	repo := NewMySQLIncidentRepository(db)

	t.Run("Create and Get Incident", func(t *testing.T) {
		occurredAt := time.Now()
		notes := "test notes"
		evidenceURI := "http://example.com"
		inc := &domain.Incident{
			ReporterID:  "jordan",
			Subject:     "Integration Test Grievance",
			Category:    "testing",
			Severity:    3,
			Description: "This is a test from Testcontainers",
			OccurredAt:  &occurredAt,
			Notes:       &notes,
			EvidenceURI: &evidenceURI,
		}

		id, err := repo.Create(ctx, inc)
		require.NoError(t, err)
		assert.Greater(t, id, uint64(0))

		fetched, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, inc.ReporterID, fetched.ReporterID)
		assert.Equal(t, inc.Subject, fetched.Subject)
		assert.Equal(t, inc.Category, fetched.Category)
		assert.Equal(t, inc.Severity, fetched.Severity)
		assert.Equal(t, inc.Description, fetched.Description)
		assert.False(t, fetched.WasForgotten)
		assert.Nil(t, fetched.OriginalHash)

		err = repo.Archive(ctx, id)
		require.NoError(t, err)

		forgotten, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, domain.StatusArchived, forgotten.Status)
		assert.Equal(t, "[REDACTED BY REQUEST]", forgotten.Subject)
		assert.Equal(t, "[REDACTED BY REQUEST]", forgotten.Description)
		assert.Nil(t, forgotten.EvidenceURI)
		assert.Nil(t, forgotten.Notes)
		assert.True(t, forgotten.WasForgotten)
		require.NotNil(t, forgotten.OriginalHash)
		assert.Len(t, *forgotten.OriginalHash, 64)
	})

	t.Run("Create persists StatusCelebrated", func(t *testing.T) {
		inc := &domain.Incident{
			ReporterID:  "jordan",
			Subject:     "Celebrated Grievance",
			Category:    "testing",
			Severity:    2,
			Description: "Should persist celebrated status",
			Status:      domain.StatusCelebrated,
		}

		id, err := repo.Create(ctx, inc)
		require.NoError(t, err)

		fetched, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, domain.StatusCelebrated, fetched.Status)
	})
}
