package datastore

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Mongo is the production Store backed by the official MongoDB driver.
type Mongo struct {
	client *mongo.Client
	db     *mongo.Database
	// txSupported is false on a standalone server (transactions need a replica set).
	txSupported bool
}

// ConnectMongo connects and detects transaction support.
func ConnectMongo(ctx context.Context, uri, dbName string) (*Mongo, error) {
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetServerSelectionTimeout(10 * time.Second))
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, nil); err != nil {
		return nil, err
	}
	m := &Mongo{client: client, db: client.Database(dbName)}
	var hello bson.M
	if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err == nil {
		_, isRS := hello["setName"]
		msg, _ := hello["msg"].(string)
		m.txSupported = isRS || msg == "isdbgrid"
	}
	return m, nil
}

// TxSupported reports whether multi-document transactions are used.
func (m *Mongo) TxSupported() bool { return m.txSupported }

func (m *Mongo) C(name string) Collection { return &mongoCol{c: m.db.Collection(name)} }

func (m *Mongo) WithTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if !m.txSupported || mongo.SessionFromContext(ctx) != nil {
		return fn(ctx)
	}
	sess, err := m.client.StartSession()
	if err != nil {
		return err
	}
	defer sess.EndSession(ctx)
	_, err = sess.WithTransaction(ctx, func(sc context.Context) (any, error) {
		return nil, fn(sc)
	})
	return err
}

func (m *Mongo) EnsureIndexes(ctx context.Context, idx []Index) error {
	for _, i := range idx {
		keys := bson.D{}
		for _, k := range i.Keys {
			dir := 1
			if k.Desc {
				dir = -1
			}
			keys = append(keys, bson.E{Key: k.Field, Value: dir})
		}
		opt := options.Index()
		if i.Unique {
			opt.SetUnique(true)
			if i.Sparse {
				// only enforce uniqueness where every key is a non-empty string
				pf := bson.M{}
				for _, k := range i.Keys {
					pf[k.Field] = bson.M{"$type": "string", "$gt": ""}
				}
				opt.SetPartialFilterExpression(pf)
			}
		}
		if _, err := m.db.Collection(i.Collection).Indexes().CreateOne(ctx, mongo.IndexModel{Keys: keys, Options: opt}); err != nil {
			return err
		}
	}
	return nil
}

func (m *Mongo) Ping(ctx context.Context) error  { return m.client.Ping(ctx, nil) }
func (m *Mongo) Close(ctx context.Context) error { return m.client.Disconnect(ctx) }

// Drop removes the database (used by integration tests).
func (m *Mongo) Drop(ctx context.Context) error { return m.db.Drop(ctx) }

type mongoCol struct{ c *mongo.Collection }

func wrap(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return ErrNotFound
	}
	if mongo.IsDuplicateKeyError(err) || strings.Contains(err.Error(), "E11000") {
		return errors.Join(ErrDuplicate, err)
	}
	return err
}

func orEmpty(f bson.M) bson.M {
	if f == nil {
		return bson.M{}
	}
	return f
}

func (c *mongoCol) Insert(ctx context.Context, doc any) error {
	_, err := c.c.InsertOne(ctx, doc)
	return wrap(err)
}

func (c *mongoCol) FindOne(ctx context.Context, filter bson.M, out any) error {
	return wrap(c.c.FindOne(ctx, orEmpty(filter)).Decode(out))
}

func (c *mongoCol) Find(ctx context.Context, filter bson.M, o FindOpts, out any) error {
	opt := options.Find()
	if len(o.Sort) > 0 {
		s := bson.D{}
		for _, f := range o.Sort {
			dir := 1
			if f.Desc {
				dir = -1
			}
			s = append(s, bson.E{Key: f.Field, Value: dir})
		}
		opt.SetSort(s)
	}
	if o.Skip > 0 {
		opt.SetSkip(o.Skip)
	}
	if o.Limit > 0 {
		opt.SetLimit(o.Limit)
	}
	cur, err := c.c.Find(ctx, orEmpty(filter), opt)
	if err != nil {
		return wrap(err)
	}
	return wrap(cur.All(ctx, out))
}

func (c *mongoCol) Count(ctx context.Context, filter bson.M) (int64, error) {
	n, err := c.c.CountDocuments(ctx, orEmpty(filter))
	return n, wrap(err)
}

func (c *mongoCol) UpdateOne(ctx context.Context, filter, update bson.M, opts ...UpdateOpts) (int64, error) {
	opt := options.UpdateOne()
	if len(opts) > 0 && opts[0].Upsert {
		opt.SetUpsert(true)
	}
	r, err := c.c.UpdateOne(ctx, orEmpty(filter), update, opt)
	if err != nil {
		return 0, wrap(err)
	}
	return r.MatchedCount, nil
}

func (c *mongoCol) UpdateMany(ctx context.Context, filter, update bson.M) (int64, error) {
	r, err := c.c.UpdateMany(ctx, orEmpty(filter), update)
	if err != nil {
		return 0, wrap(err)
	}
	return r.MatchedCount, nil
}

func (c *mongoCol) DeleteOne(ctx context.Context, filter bson.M) (int64, error) {
	r, err := c.c.DeleteOne(ctx, orEmpty(filter))
	if err != nil {
		return 0, wrap(err)
	}
	return r.DeletedCount, nil
}

func (c *mongoCol) DeleteMany(ctx context.Context, filter bson.M) (int64, error) {
	r, err := c.c.DeleteMany(ctx, orEmpty(filter))
	if err != nil {
		return 0, wrap(err)
	}
	return r.DeletedCount, nil
}
