package database

import (
	"database/sql"
	"errors"
	"io"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestWithTransaction_PanicRollsBack(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectRollback()

	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = WithTransaction(db, func(*sql.Tx) error { panic("boom") })
	}()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

type brokenDriver struct{}

func (brokenDriver) Open(ConnectionConfig) (*sql.DB, error) { return nil, io.ErrUnexpectedEOF }
func (brokenDriver) Name() string                           { return "broken" }

// The driver's error must stay reachable with errors.Is and errors.As.
func TestErrors_KeepTheCause(t *testing.T) {
	m := NewManager()
	m.RegisterDriver("broken", brokenDriver{})
	if err := m.AddConnection("a", ConnectionConfig{Driver: "broken"}); err != nil {
		t.Fatal(err)
	}
	_, err := m.Connection("a")
	if !errors.Is(err, ErrConnectionFailed) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Connection: %v does not wrap both errors", err)
	}

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectCommit().WillReturnError(io.ErrUnexpectedEOF)
	err = WithTransaction(db, func(*sql.Tx) error { return nil })
	if !errors.Is(err, ErrTransactionFailed) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("WithTransaction: %v does not wrap both errors", err)
	}
}
