package store

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/golang-migrate/migrate/v4"
	driver "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// update applies the migrations that a database lacks, over a connection of its own.
func update(at *pgx.ConnConfig, files fs.FS) error {
	from, unread := iofs.New(files, "migrations")
	to, refused := driver.WithInstance(stdlib.OpenDB(*at), &driver.Config{})
	if err := errors.Join(unread, refused); err != nil {
		return err
	}
	m, err := migrate.NewWithInstance("", from, "", to)
	if err == nil {
		err = m.Up()
	}
	if errors.Is(err, migrate.ErrNoChange) {
		err = nil
	}
	if err != nil {
		err = fmt.Errorf("the tables cannot be brought up to date: %w", err)
	}
	source, database := m.Close()
	return errors.Join(err, source, database)
}
