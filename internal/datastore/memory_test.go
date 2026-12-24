package datastore

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type item struct {
	ID      string    `bson:"_id"`
	Owner   string    `bson:"owner"`
	Roles   []string  `bson:"roles"`
	Price   int64     `bson:"price"`
	Rating  float64   `bson:"rating"`
	Created time.Time `bson:"created"`
	Tags    []tag     `bson:"tags"`
	Deleted bool      `bson:"deleted,omitempty"`
}

type tag struct {
	Name string `bson:"name"`
	N    int    `bson:"n"`
}

func TestMemoryQueryAndUpdate(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	_ = s.EnsureIndexes(ctx, []Index{{Collection: "items", Keys: []SortField{{Field: "owner"}}, Unique: true}})
	c := s.C("items")
	now := time.Now().UTC().Truncate(time.Millisecond)
	for i, o := range []string{"a", "b", "c"} {
		if err := c.Insert(ctx, item{ID: o, Owner: o, Roles: []string{"customer"}, Price: int64(100 * (i + 1)), Rating: 4.5, Created: now.Add(time.Duration(i) * time.Hour), Tags: []tag{{Name: "x", N: i}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Insert(ctx, item{ID: "d", Owner: "a"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("want duplicate, got %v", err)
	}
	var got []item
	if err := c.Find(ctx, bson.M{"price": bson.M{"$gte": 200}, "roles": "customer"}, FindOpts{Sort: []SortField{{Field: "price", Desc: true}}}, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "c" {
		t.Fatalf("unexpected %+v", got)
	}
	if !got[0].Created.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("time roundtrip: %v", got[0].Created)
	}
	n, err := c.UpdateOne(ctx, bson.M{"_id": "a"}, bson.M{"$addToSet": bson.M{"roles": "florist"}, "$inc": bson.M{"price": 5}})
	if err != nil || n != 1 {
		t.Fatal(err, n)
	}
	var a item
	_ = c.FindOne(ctx, bson.M{"roles": bson.M{"$in": bson.A{"florist"}}}, &a)
	if a.ID != "a" || a.Price != 105 || len(a.Roles) != 2 {
		t.Fatalf("update failed %+v", a)
	}
	cnt, _ := c.Count(ctx, bson.M{"tags": bson.M{"$elemMatch": bson.M{"n": bson.M{"$gte": 1}}}})
	if cnt != 2 {
		t.Fatalf("elemMatch count %d", cnt)
	}
	cnt, _ = c.Count(ctx, bson.M{"deleted": bson.M{"$ne": true}, "created": bson.M{"$lt": now.Add(90 * time.Minute)}})
	if cnt != 2 {
		t.Fatalf("date filter count %d", cnt)
	}
	cnt, _ = c.Count(ctx, bson.M{"owner": bson.M{"$regex": "^B", "$options": "i"}})
	if cnt != 1 {
		t.Fatalf("regex count %d", cnt)
	}
	// rollback on error
	_ = s.WithTx(ctx, func(ctx context.Context) error {
		_, _ = c.DeleteMany(ctx, bson.M{})
		return errors.New("boom")
	})
	if cnt, _ = c.Count(ctx, nil); cnt != 3 {
		t.Fatalf("rollback failed: %d", cnt)
	}
	// upsert
	_, _ = s.C("carts").UpdateOne(ctx, bson.M{"customerId": "u1"}, bson.M{"$push": bson.M{"items": bson.M{"p": "x"}}}, UpdateOpts{Upsert: true})
	var cart bson.M
	if err := s.C("carts").FindOne(ctx, bson.M{"customerId": "u1"}, &cart); err != nil {
		t.Fatal(err)
	}
}
