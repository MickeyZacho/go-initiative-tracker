package dao

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
)

func TestNotFoundWrapsErrNoRows(t *testing.T) {
	t.Parallel()
	err := notFound(sql.ErrNoRows)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	// The driver error must stay reachable for logs and legacy checks.
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("err = %v, want wrappers to include sql.ErrNoRows", err)
	}
}

func TestNotFoundPassesOtherErrorsThrough(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	if got := notFound(boom); got != boom {
		t.Fatalf("notFound(boom) = %v, want boom untouched", got)
	}
}

func TestDuplicateKeyRecognisesUniqueViolation(t *testing.T) {
	t.Parallel()
	err := duplicateKey(&pq.Error{Code: "23505", Message: "duplicate key value violates unique constraint"})
	if !errors.Is(err, ErrDuplicate) {
		t.Fatalf("err = %v, want ErrDuplicate", err)
	}
	var pqErr *pq.Error
	if !errors.As(err, &pqErr) || pqErr.Code != "23505" {
		t.Fatalf("err = %v, want wrappers to include the pq.Error", err)
	}
}

func TestDuplicateKeyIgnoresOtherFailures(t *testing.T) {
	t.Parallel()
	for _, err := range []error{
		&pq.Error{Code: "23503", Message: "foreign key violation"},
		errors.New("connection reset"),
	} {
		if got := duplicateKey(err); got != err {
			t.Fatalf("duplicateKey(%v) = %v, want untouched", err, got)
		}
	}
}

// GetByID is the DAO call every access check funnels through, so it must report
// a missing encounter as ErrNotFound rather than a raw sql.ErrNoRows.
func TestEncounterGetByIDMissingIsErrNotFound(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open mock database: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery("FROM encounters WHERE id").WithArgs(42).
		WillReturnError(sql.ErrNoRows)

	_, err = NewEncounterDAO(db).GetByID(42)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unmet sqlmock expectations: %v", err)
	}
}
