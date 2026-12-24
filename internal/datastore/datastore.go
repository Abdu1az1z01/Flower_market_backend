// Package datastore is the thin storage abstraction under the repository layer.
//
// Repositories talk to a Collection using MongoDB filter/update documents (bson.M).
// Two implementations exist:
//   - Mongo  (production) – the official MongoDB Go driver.
//   - Memory (tests/dev)  – an in-process store that understands the subset of the
//     MongoDB query language the repositories use, including unique indexes.
//
// Keeping one code path for both lets the business-rule tests run without a
// database server while CI also runs them against a real MongoDB.
package datastore

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	// ErrNotFound is returned by FindOne when nothing matches.
	ErrNotFound = errors.New("datastore: not found")
	// ErrDuplicate is returned when a unique index would be violated.
	ErrDuplicate = errors.New("datastore: duplicate key")
)

// SortField orders results; Desc=true sorts descending.
type SortField struct {
	Field string
	Desc  bool
}

// FindOpts controls ordering and paging of Find.
type FindOpts struct {
	Sort  []SortField
	Skip  int64
	Limit int64
}

// UpdateOpts controls UpdateOne.
type UpdateOpts struct {
	Upsert bool
}

// Collection is the subset of MongoDB collection behaviour used by repositories.
type Collection interface {
	Insert(ctx context.Context, doc any) error
	FindOne(ctx context.Context, filter bson.M, out any) error
	Find(ctx context.Context, filter bson.M, opts FindOpts, out any) error
	Count(ctx context.Context, filter bson.M) (int64, error)
	UpdateOne(ctx context.Context, filter, update bson.M, opts ...UpdateOpts) (matched int64, err error)
	UpdateMany(ctx context.Context, filter, update bson.M) (matched int64, err error)
	DeleteOne(ctx context.Context, filter bson.M) (int64, error)
	DeleteMany(ctx context.Context, filter bson.M) (int64, error)
}

// Index describes an index to create on a collection.
type Index struct {
	Collection string
	Keys       []SortField
	Unique     bool
	// Sparse unique indexes ignore documents where any key is missing/empty.
	Sparse bool
}

// Store is a database: named collections plus transactions.
type Store interface {
	C(name string) Collection
	// WithTx runs fn atomically where the backend supports it (MongoDB replica set
	// transactions, a global lock + rollback in Memory). On a standalone MongoDB
	// fn simply runs without a transaction.
	WithTx(ctx context.Context, fn func(ctx context.Context) error) error
	EnsureIndexes(ctx context.Context, idx []Index) error
	Ping(ctx context.Context) error
	Close(ctx context.Context) error
}
