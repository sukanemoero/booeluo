package main

import (
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/storage"
)

// newStorageStore returns the fenced storage.Store of the role.
//
// INTEGRATION NOTE (Lead): the PostgreSQL implementation is delivered by
// the persistence work package (postgres.NewStorageStore). Replace the body
// with `return postgres.NewStorageStore(pool), nil` when integrating; until
// then the role refuses to start after its startup checks.
var newStorageStore = func(pool *pgxpool.Pool) (storage.Store, error) {
	_ = pool
	return nil, errors.New("storage store is not integrated in this build (postgres.NewStorageStore)")
}
