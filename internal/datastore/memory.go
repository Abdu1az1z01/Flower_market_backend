package datastore

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Memory is an in-process Store used by tests and local demos.
type Memory struct {
	mu      sync.Mutex
	txMu    sync.Mutex // serialises WithTx blocks
	cols    map[string]*memCol
	indexes map[string][]Index
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{cols: map[string]*memCol{}, indexes: map[string][]Index{}}
}

type memCol struct {
	name string
	s    *Memory
	docs []map[string]any // normalized documents in insertion order
}

func (m *Memory) C(name string) Collection {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cols[name]
	if !ok {
		c = &memCol{name: name, s: m}
		m.cols[name] = c
	}
	return c
}

type txKey struct{}

// WithTx takes a global lock and snapshots every collection; on error the snapshot is restored.
func (m *Memory) WithTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if ctx.Value(txKey{}) != nil { // nested: join the outer transaction
		return fn(ctx)
	}
	m.txMu.Lock()
	defer m.txMu.Unlock()
	m.mu.Lock()
	snap := map[string][]map[string]any{}
	for n, c := range m.cols {
		cp := make([]map[string]any, len(c.docs))
		for i, d := range c.docs {
			cp[i] = deepCopy(d).(map[string]any)
		}
		snap[n] = cp
	}
	m.mu.Unlock()
	if err := fn(context.WithValue(ctx, txKey{}, true)); err != nil {
		m.mu.Lock()
		for n, c := range m.cols {
			if docs, ok := snap[n]; ok {
				c.docs = docs
			} else {
				c.docs = nil
			}
		}
		m.mu.Unlock()
		return err
	}
	return nil
}

func (m *Memory) EnsureIndexes(_ context.Context, idx []Index) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, i := range idx {
		if i.Unique {
			m.indexes[i.Collection] = append(m.indexes[i.Collection], i)
		}
	}
	return nil
}

func (m *Memory) Ping(context.Context) error  { return nil }
func (m *Memory) Close(context.Context) error { return nil }

// toDoc converts any value (struct, bson.M) into a normalized document.
func toDoc(v any) (map[string]any, error) {
	raw, err := bson.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m bson.M
	if err := bson.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return normalize(m).(map[string]any), nil
}

func normFilter(f bson.M) map[string]any {
	if f == nil {
		return map[string]any{}
	}
	return normalize(f).(map[string]any)
}

// denormalize turns stored values back into BSON-friendly ones for decoding.
func denormalize(v any) any {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
		return x
	case dateVal:
		return bson.DateTime(int64(x))
	case map[string]any:
		m := bson.M{}
		for k, val := range x {
			m[k] = denormalize(val)
		}
		return m
	case []any:
		a := bson.A{}
		for _, val := range x {
			a = append(a, denormalize(val))
		}
		return a
	}
	return v
}

func decodeInto(doc map[string]any, out any) error {
	raw, err := bson.Marshal(denormalize(doc))
	if err != nil {
		return err
	}
	return bson.Unmarshal(raw, out)
}

func deepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, val := range x {
			m[k] = deepCopy(val)
		}
		return m
	case []any:
		a := make([]any, len(x))
		for i, val := range x {
			a[i] = deepCopy(val)
		}
		return a
	}
	return v
}

func (c *memCol) uniqueViolation(doc map[string]any, skip int) error {
	for _, idx := range c.s.indexes[c.name] {
		key := make([]any, len(idx.Keys))
		empty := false
		for i, k := range idx.Keys {
			key[i] = firstOrNil(doc, k.Field)
			if key[i] == nil || key[i] == "" {
				empty = true
			}
		}
		if idx.Sparse && empty {
			continue
		}
		for j, other := range c.docs {
			if j == skip {
				continue
			}
			same := true
			for i, k := range idx.Keys {
				if !equal(firstOrNil(other, k.Field), key[i]) && !(key[i] == nil && firstOrNil(other, k.Field) == nil) {
					same = false
					break
				}
			}
			if same {
				return fmt.Errorf("%w: %s %v", ErrDuplicate, c.name, key)
			}
		}
	}
	return nil
}

func (c *memCol) Insert(_ context.Context, v any) error {
	doc, err := toDoc(v)
	if err != nil {
		return err
	}
	if _, ok := doc["_id"]; !ok {
		doc["_id"] = bson.NewObjectID().Hex()
	}
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	for _, d := range c.docs {
		if equal(d["_id"], doc["_id"]) {
			return fmt.Errorf("%w: %s _id", ErrDuplicate, c.name)
		}
	}
	if err := c.uniqueViolation(doc, -1); err != nil {
		return err
	}
	c.docs = append(c.docs, doc)
	return nil
}

func (c *memCol) selectIdx(filter bson.M) ([]int, error) {
	f := normFilter(filter)
	var out []int
	for i, d := range c.docs {
		ok, err := matches(d, f)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, i)
		}
	}
	return out, nil
}

func (c *memCol) FindOne(_ context.Context, filter bson.M, out any) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	idx, err := c.selectIdx(filter)
	if err != nil {
		return err
	}
	if len(idx) == 0 {
		return ErrNotFound
	}
	return decodeInto(c.docs[idx[0]], out)
}

func (c *memCol) Find(_ context.Context, filter bson.M, opts FindOpts, out any) error {
	c.s.mu.Lock()
	idx, err := c.selectIdx(filter)
	if err != nil {
		c.s.mu.Unlock()
		return err
	}
	docs := make([]map[string]any, len(idx))
	for i, j := range idx {
		docs[i] = deepCopy(c.docs[j]).(map[string]any)
	}
	c.s.mu.Unlock()
	if len(opts.Sort) > 0 {
		sortDocs(docs, opts.Sort)
	}
	if opts.Skip > 0 {
		if int(opts.Skip) >= len(docs) {
			docs = nil
		} else {
			docs = docs[opts.Skip:]
		}
	}
	if opts.Limit > 0 && int(opts.Limit) < len(docs) {
		docs = docs[:opts.Limit]
	}
	rv := reflect.ValueOf(out)
	if rv.Kind() != reflect.Pointer || rv.Elem().Kind() != reflect.Slice {
		return fmt.Errorf("Find needs a pointer to a slice")
	}
	slice := reflect.MakeSlice(rv.Elem().Type(), 0, len(docs))
	for _, d := range docs {
		el := reflect.New(rv.Elem().Type().Elem())
		if err := decodeInto(d, el.Interface()); err != nil {
			return err
		}
		slice = reflect.Append(slice, el.Elem())
	}
	rv.Elem().Set(slice)
	return nil
}

func (c *memCol) Count(_ context.Context, filter bson.M) (int64, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	idx, err := c.selectIdx(filter)
	return int64(len(idx)), err
}

func (c *memCol) update(filter, update bson.M, many bool, opts UpdateOpts) (int64, error) {
	upd := normFilter(update)
	for k := range upd {
		if !strings.HasPrefix(k, "$") {
			return 0, fmt.Errorf("update document must use operators, got %q", k)
		}
	}
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	idx, err := c.selectIdx(filter)
	if err != nil {
		return 0, err
	}
	if len(idx) == 0 && opts.Upsert {
		doc := map[string]any{}
		for k, v := range normFilter(filter) {
			if strings.HasPrefix(k, "$") {
				continue
			}
			if vm, ok := v.(map[string]any); ok && isOperatorDoc(vm) {
				continue
			}
			setPath(doc, k, v)
		}
		if err := applyUpdate(doc, upd, true); err != nil {
			return 0, err
		}
		if _, ok := doc["_id"]; !ok {
			doc["_id"] = bson.NewObjectID().Hex()
		}
		if err := c.uniqueViolation(doc, -1); err != nil {
			return 0, err
		}
		c.docs = append(c.docs, doc)
		return 0, nil
	}
	if !many && len(idx) > 1 {
		idx = idx[:1]
	}
	for _, i := range idx {
		cp := deepCopy(c.docs[i]).(map[string]any)
		if err := applyUpdate(cp, upd, false); err != nil {
			return 0, err
		}
		for k, v := range cp {
			if f, ok := v.(float64); ok {
				cp[k] = round(f)
			}
		}
		if err := c.uniqueViolation(cp, i); err != nil {
			return 0, err
		}
		c.docs[i] = cp
	}
	return int64(len(idx)), nil
}

func (c *memCol) UpdateOne(_ context.Context, filter, update bson.M, opts ...UpdateOpts) (int64, error) {
	var o UpdateOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	return c.update(filter, update, false, o)
}

func (c *memCol) UpdateMany(_ context.Context, filter, update bson.M) (int64, error) {
	return c.update(filter, update, true, UpdateOpts{})
}

func (c *memCol) del(filter bson.M, many bool) (int64, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	idx, err := c.selectIdx(filter)
	if err != nil {
		return 0, err
	}
	if !many && len(idx) > 1 {
		idx = idx[:1]
	}
	drop := map[int]bool{}
	for _, i := range idx {
		drop[i] = true
	}
	kept := c.docs[:0:0]
	for i, d := range c.docs {
		if !drop[i] {
			kept = append(kept, d)
		}
	}
	c.docs = kept
	return int64(len(idx)), nil
}

func (c *memCol) DeleteOne(_ context.Context, filter bson.M) (int64, error) {
	return c.del(filter, false)
}
func (c *memCol) DeleteMany(_ context.Context, filter bson.M) (int64, error) {
	return c.del(filter, true)
}
