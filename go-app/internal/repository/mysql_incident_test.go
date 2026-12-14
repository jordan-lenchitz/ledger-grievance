package repository

import (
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

	_, err = repo.List(t.Context(), domain.ListParams{Limit: 10, Offset: 0})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream corrupted")
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLIncidentRepository_Create_Errors(t *testing.T) {
	t.Run("exec error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectExec("INSERT INTO incidents").WillReturnError(errors.New("insert failed"))

		_, err = repo.Create(t.Context(), &domain.Incident{ReporterID: "jordan"})
		require.ErrorContains(t, err, "insert failed")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("last insert id error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectExec("INSERT INTO incidents").
			WillReturnResult(sqlmock.NewErrorResult(errors.New("no last id")))

		_, err = repo.Create(t.Context(), &domain.Incident{ReporterID: "jordan"})
		require.ErrorContains(t, err, "no last id")
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestMySQLIncidentRepository_GetByID_DBError(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewMySQLIncidentRepository(db)
	mock.ExpectQuery("SELECT id, reporter_id").WithArgs(uint64(7)).WillReturnError(errors.New("connection reset"))

	_, err = repo.GetByID(t.Context(), 7)
	require.ErrorContains(t, err, "connection reset")
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLIncidentRepository_List(t *testing.T) {
	cols := []string{
		"id", "reporter_id", "occurred_at", "recorded_at", "subject", "category",
		"severity", "description", "evidence_uri", "requires_accommodation",
		"status", "notes", "was_forgotten", "original_hash",
	}

	t.Run("count-only fast path with all filters", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM incidents WHERE reporter_id = \\? AND status = \\? AND category = \\? AND \\(subject LIKE \\? OR description LIKE \\? OR notes LIKE \\?\\)").
			WithArgs("jordan", "reported", "technical", "%slow%", "%slow%", "%slow%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(4))

		res, err := repo.List(t.Context(), domain.ListParams{
			ReporterID: "jordan",
			Status:     "reported",
			Category:   "technical",
			Query:      "slow",
			Limit:      0,
		})
		require.NoError(t, err)
		assert.Equal(t, 4, res.Total)
		assert.Empty(t, res.Data)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("happy path with rows", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		now := time.Now()
		mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM incidents WHERE reporter_id = \\?").
			WithArgs("jordan").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

		rows := sqlmock.NewRows(cols).
			AddRow(1, "jordan", &now, now, "s1", "cat", 2, "d1", nil, false, "reported", nil, false, nil).
			AddRow(2, "jordan", nil, now, "s2", "cat", 3, "d2", nil, true, "celebrated", "note", false, nil)
		mock.ExpectQuery("SELECT id, reporter_id").
			WithArgs("jordan", 10, 0).
			WillReturnRows(rows)

		res, err := repo.List(t.Context(), domain.ListParams{ReporterID: "jordan", Limit: 10, Offset: 0})
		require.NoError(t, err)
		assert.Equal(t, 2, res.Total)
		require.Len(t, res.Data, 2)
		assert.Equal(t, "s1", res.Data[0].Subject)
		assert.Equal(t, "s2", res.Data[1].Subject)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("count query error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM incidents").WillReturnError(errors.New("count boom"))

		_, err = repo.List(t.Context(), domain.ListParams{Limit: 10})
		require.ErrorContains(t, err, "count boom")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("select query error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM incidents").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery("SELECT id, reporter_id").
			WithArgs(10, 0).
			WillReturnError(errors.New("select boom"))

		_, err = repo.List(t.Context(), domain.ListParams{Limit: 10, Offset: 0})
		require.ErrorContains(t, err, "select boom")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("scan error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM incidents").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		rows := sqlmock.NewRows(cols).
			AddRow("not-a-uint", "jordan", nil, time.Now(), "s1", "cat", 2, "d1", nil, false, "reported", nil, false, nil)
		mock.ExpectQuery("SELECT id, reporter_id").
			WithArgs(10, 0).
			WillReturnRows(rows)

		_, err = repo.List(t.Context(), domain.ListParams{Limit: 10, Offset: 0})
		require.Error(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestMySQLIncidentRepository_Update(t *testing.T) {
	status := domain.StatusResolved
	notes := "all good"
	category := "ops"
	severity := uint8(4)
	evidence := "fmt"

	t.Run("empty patch is no-op", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		require.NoError(t, repo.Update(t.Context(), 1, domain.IncidentPatch{}))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("all fields updated", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectExec("UPDATE incidents SET status = \\?, notes = \\?, category = \\?, severity = \\?, evidence_uri = \\? WHERE id = \\?").
			WithArgs(status, notes, category, severity, evidence, uint64(5)).
			WillReturnResult(sqlmock.NewResult(0, 1))

		err = repo.Update(t.Context(), 5, domain.IncidentPatch{
			Status:      &status,
			Notes:       &notes,
			Category:    &category,
			Severity:    &severity,
			EvidenceURI: &evidence,
		})
		require.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("exec error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectExec("UPDATE incidents SET status = \\? WHERE id = \\?").
			WithArgs(status, uint64(5)).
			WillReturnError(errors.New("update failed"))

		err = repo.Update(t.Context(), 5, domain.IncidentPatch{Status: &status})
		require.ErrorContains(t, err, "update failed")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("rows affected error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectExec("UPDATE incidents SET status = \\? WHERE id = \\?").
			WithArgs(status, uint64(5)).
			WillReturnResult(sqlmock.NewErrorResult(errors.New("rows affected boom")))

		err = repo.Update(t.Context(), 5, domain.IncidentPatch{Status: &status})
		require.ErrorContains(t, err, "rows affected boom")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("zero rows affected returns ErrNotFound", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectExec("UPDATE incidents SET status = \\? WHERE id = \\?").
			WithArgs(status, uint64(999)).
			WillReturnResult(sqlmock.NewResult(0, 0))

		err = repo.Update(t.Context(), 999, domain.IncidentPatch{Status: &status})
		assert.ErrorIs(t, err, domain.ErrNotFound)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestMySQLIncidentRepository_Archive_Errors(t *testing.T) {
	t.Run("begin tx error", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectBegin().WillReturnError(errors.New("tx failed"))

		err = repo.Archive(t.Context(), 1)
		require.ErrorContains(t, err, "tx failed")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("select db error rolls back", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT subject, description FROM incidents WHERE id = ?").
			WithArgs(uint64(1)).
			WillReturnError(errors.New("select err"))
		mock.ExpectRollback()

		err = repo.Archive(t.Context(), 1)
		require.ErrorContains(t, err, "select err")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("update exec error rolls back", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT subject, description FROM incidents WHERE id = ?").
			WithArgs(uint64(1)).
			WillReturnRows(sqlmock.NewRows([]string{"subject", "description"}).AddRow("sub", "desc"))
		mock.ExpectExec("UPDATE incidents SET status = 'archived'").
			WillReturnError(errors.New("exec err"))
		mock.ExpectRollback()

		err = repo.Archive(t.Context(), 1)
		require.ErrorContains(t, err, "exec err")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("rows affected error rolls back", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT subject, description FROM incidents WHERE id = ?").
			WithArgs(uint64(1)).
			WillReturnRows(sqlmock.NewRows([]string{"subject", "description"}).AddRow("sub", "desc"))
		mock.ExpectExec("UPDATE incidents SET status = 'archived'").
			WillReturnResult(sqlmock.NewErrorResult(errors.New("rows err")))
		mock.ExpectRollback()

		err = repo.Archive(t.Context(), 1)
		require.ErrorContains(t, err, "rows err")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("zero rows affected returns ErrNotFound", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewMySQLIncidentRepository(db)
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT subject, description FROM incidents WHERE id = ?").
			WithArgs(uint64(1)).
			WillReturnRows(sqlmock.NewRows([]string{"subject", "description"}).AddRow("sub", "desc"))
		mock.ExpectExec("UPDATE incidents SET status = 'archived'").
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectRollback()

		err = repo.Archive(t.Context(), 1)
		assert.ErrorIs(t, err, domain.ErrNotFound)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
