package dao

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/lib/pq"
)

// Sentinel errors the DAO layer returns so handlers can map an outcome to an
// HTTP status without inspecting driver-specific errors or matching strings.
// They are wrapped (with %w) so the original cause stays in the chain for logs
// and for errors.Is checks against the standard library.
var (
	// ErrNotFound reports that the requested row does not exist.
	ErrNotFound = errors.New("not found")
	// ErrDuplicate reports a unique-constraint violation: the row already exists.
	ErrDuplicate = errors.New("already exists")
	// ErrNotInEncounter reports a character id that is not a combatant in the
	// encounter it was addressed through.
	ErrNotInEncounter = errors.New("character not in encounter")
	// ErrNoCombatants reports an encounter with no (visible) combatants, which
	// cannot start or advance a fight.
	ErrNoCombatants = errors.New("encounter has no characters")
)

// notFound translates sql.ErrNoRows into ErrNotFound, keeping the driver error
// in the chain (errors.Is(err, sql.ErrNoRows) still holds). Other errors pass
// through untouched.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

// duplicateKey translates a PostgreSQL unique-violation (SQLSTATE 23505) into
// ErrDuplicate, keeping the driver error in the chain. Other errors pass
// through untouched.
func duplicateKey(err error) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return fmt.Errorf("%w: %w", ErrDuplicate, err)
	}
	return err
}
