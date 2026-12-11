package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMySQLIncidentRepository_GetByID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewMySQLIncidentRepository(db)

	now := time.Now()
	rows := sqlmock.NewRows([]string{"id", "reporter_id", "occurred_at", "recorded_at", "subject", "category", "severity", "description", "evidence_uri", "requires_accommodation", "status", "notes", "was_forgotten", "original_hash"}).
		AddRow(1, "jordan", &now, now, "subject", "cat", 1, "desc", nil, false, "reported", "notes", false, nil)

	mock.ExpectQuery("SELECT id, reporter_id, occurred_at, recorded_at, subject, category, severity, description, evidence_uri, requires_accommodation, status, notes, was_forgotten, original_hash FROM incidents WHERE id = ?").
		WithArgs(uint64(1)).
		WillReturnRows(rows)

	inc, err := repo.GetByID(t.Context(), 1)
	require.NoError(t, err)
	require.NotNil(t, inc)
	assert.Equal(t, uint64(1), inc.ID)
	assert.Equal(t, "jordan", inc.ReporterID)
	assert.False(t, inc.WasForgotten)
	assert.Nil(t, inc.OriginalHash)
}

func TestMySQLIncidentRepository_GetByID_NotFound(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewMySQLIncidentRepository(db)
	mock.ExpectQuery("SELECT id, reporter_id").WithArgs(uint64(999)).WillReturnError(sql.ErrNoRows)

	_, err = repo.GetByID(t.Context(), 999)
	assert.ErrorIs(t, err, domain.ErrNotFound)
}

func TestMySQLIncidentRepository_Archive(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewMySQLIncidentRepository(db)

	mock.ExpectBegin()
	selectRows := sqlmock.NewRows([]string{"subject", "description"}).
		AddRow("secret subject", "secret description")
	mock.ExpectQuery("SELECT subject, description FROM incidents WHERE id = ?").
		WithArgs(uint64(1)).
		WillReturnRows(selectRows)

	sum := sha256.Sum256([]byte("secret subject:secret description"))
	expectedHash := hex.EncodeToString(sum[:])

	mock.ExpectExec("UPDATE incidents SET status = 'archived', subject = '\\[REDACTED BY REQUEST\\]', description = '\\[REDACTED BY REQUEST\\]', evidence_uri = NULL, notes = NULL, was_forgotten = TRUE, original_hash = \\? WHERE id = \\?").
		WithArgs(expectedHash, uint64(1)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err = repo.Archive(t.Context(), 1)
	require.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLIncidentRepository_Archive_NotFoundRollsBack(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewMySQLIncidentRepository(db)

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT subject, description FROM incidents WHERE id = ?").
		WithArgs(uint64(404)).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectRollback()

	err = repo.Archive(t.Context(), 404)
	assert.ErrorIs(t, err, domain.ErrNotFound)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLIncidentRepository_Create_PersistsStatus(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewMySQLIncidentRepository(db)
	notes := "celebration note"

	mock.ExpectExec("INSERT INTO incidents").
		WithArgs("jordan", nil, "subject", "technical", uint8(2), "desc", nil, domain.StatusCelebrated, &notes, false).
		WillReturnResult(sqlmock.NewResult(42, 1))

	id, err := repo.Create(t.Context(), &domain.Incident{
		ReporterID:  "jordan",
		Subject:     "subject",
		Category:    "technical",
		Severity:    2,
		Description: "desc",
		Status:      domain.StatusCelebrated,
		Notes:       &notes,
	})
	require.NoError(t, err)
	assert.Equal(t, uint64(42), id)

	mock.ExpectExec("INSERT INTO incidents").
		WithArgs("jordan", nil, "subject", "technical", uint8(1), "desc", nil, domain.StatusReported, nil, false).
		WillReturnResult(sqlmock.NewResult(43, 1))

	id, err = repo.Create(t.Context(), &domain.Incident{
		ReporterID:  "jordan",
		Subject:     "subject",
		Category:    "technical",
		Severity:    1,
		Description: "desc",
	})
	require.NoError(t, err)
	assert.Equal(t, uint64(43), id)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLIncidentRepository_List_RowsErr(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewMySQLIncidentRepository(db)

	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM incidents").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	now := time.Now()
	rows := sqlmock.NewRows([]string{"id", "reporter_id", "occurred_at", "recorded_at", "subject", "category", "severity", "description", "evidence_uri", "requires_accommodation", "status", "notes", "was_forgotten", "original_hash"}).
		AddRow(1, "jordan", &now, now, "subject", "cat", 1, "desc", nil, false, "reported", "notes", false, nil).
		RowError(0, errors.New("stream corrupted"))

	mock.ExpectQuery("SELECT id, reporter_id").
		WithArgs(10, 0).
		WillReturnRows(rows)

	_, err = repo.List(context.Background(), domain.ListParams{Limit: 10, Offset: 0})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream corrupted")
	assert.NoError(t, mock.ExpectationsWereMet())
}
