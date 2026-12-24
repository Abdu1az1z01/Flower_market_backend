package datastore

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// normalize converts BSON-ish values into a small set of comparable Go types:
// float64 for numbers, int64 millis for dates, map[string]any, []any, string, bool, nil.
func normalize(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int:
		return float64(x)
	case int8:
		return float64(x)
	case int16:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint:
		return float64(x)
	case uint32:
		return float64(x)
	case uint64:
		return float64(x)
	case float32:
		return float64(x)
	case float64:
		return x
	case time.Time:
		return dateVal(x.UnixMilli())
	case bson.DateTime:
		return dateVal(int64(x))
	case bson.ObjectID:
		return x.Hex()
	case bson.M:
		m := make(map[string]any, len(x))
		for k, val := range x {
			m[k] = normalize(val)
		}
		return m
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, val := range x {
			m[k] = normalize(val)
		}
		return m
	case bson.D:
		m := make(map[string]any, len(x))
		for _, e := range x {
			m[e.Key] = normalize(e.Value)
		}
		return m
	case bson.A:
		a := make([]any, len(x))
		for i, val := range x {
			a[i] = normalize(val)
		}
		return a
	case []any:
		a := make([]any, len(x))
		for i, val := range x {
			a[i] = normalize(val)
		}
		return a
	case []string:
		a := make([]any, len(x))
		for i, val := range x {
			a[i] = val
		}
		return a
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Slice {
		a := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			a[i] = normalize(rv.Index(i).Interface())
		}
		return a
	}
	if rv.Kind() == reflect.String {
		return rv.String()
	}
	return v
}

// dateVal marks a normalized date so it compares numerically but stays distinct from numbers.
type dateVal int64

// getPath returns all values reachable at a dot path (arrays fan out), plus whether the path exists.
func getPath(doc any, path string) ([]any, bool) {
	parts := strings.Split(path, ".")
	cur := []any{doc}
	found := false
	for i, p := range parts {
		var next []any
		for _, c := range cur {
			switch x := c.(type) {
			case map[string]any:
				if v, ok := x[p]; ok {
					next = append(next, v)
					if i == len(parts)-1 {
						found = true
					}
				}
			case []any:
				// numeric index or fan-out over elements
				var idx int
				if _, err := fmt.Sscanf(p, "%d", &idx); err == nil && fmt.Sprint(idx) == p {
					if idx < len(x) {
						next = append(next, x[idx])
						if i == len(parts)-1 {
							found = true
						}
					}
					continue
				}
				for _, el := range x {
					if m, ok := el.(map[string]any); ok {
						if v, ok := m[p]; ok {
							next = append(next, v)
							if i == len(parts)-1 {
								found = true
							}
						}
					}
				}
			}
		}
		cur = next
	}
	return cur, found
}

// candidates expands arrays so that {field: v} matches when the array contains v.
func candidates(vals []any) []any {
	var out []any
	for _, v := range vals {
		out = append(out, v)
		if a, ok := v.([]any); ok {
			out = append(out, a...)
		}
	}
	return out
}

func typeRank(v any) int {
	switch v.(type) {
	case nil:
		return 0
	case float64:
		return 1
	case string:
		return 2
	case map[string]any:
		return 3
	case []any:
		return 4
	case bool:
		return 5
	case dateVal:
		return 6
	}
	return 7
}

// compare returns -1/0/1 and whether the values are comparable (same type class).
func compare(a, b any) (int, bool) {
	if typeRank(a) != typeRank(b) {
		return 0, false
	}
	switch x := a.(type) {
	case nil:
		return 0, true
	case float64:
		y := b.(float64)
		switch {
		case x < y:
			return -1, true
		case x > y:
			return 1, true
		}
		return 0, true
	case dateVal:
		y := b.(dateVal)
		switch {
		case x < y:
			return -1, true
		case x > y:
			return 1, true
		}
		return 0, true
	case string:
		return strings.Compare(x, b.(string)), true
	case bool:
		y := b.(bool)
		if x == y {
			return 0, true
		}
		if !x {
			return -1, true
		}
		return 1, true
	}
	if reflect.DeepEqual(a, b) {
		return 0, true
	}
	return 0, false
}

func equal(a, b any) bool {
	c, ok := compare(a, b)
	return ok && c == 0
}

// matches reports whether doc satisfies a MongoDB-style filter.
func matches(doc map[string]any, filter map[string]any) (bool, error) {
	for k, cond := range filter {
		switch k {
		case "$and", "$or", "$nor":
			list, ok := cond.([]any)
			if !ok {
				return false, fmt.Errorf("%s needs an array", k)
			}
			anyOK, allOK := false, true
			for _, sub := range list {
				sm, ok := sub.(map[string]any)
				if !ok {
					return false, fmt.Errorf("%s element must be a document", k)
				}
				r, err := matches(doc, sm)
				if err != nil {
					return false, err
				}
				anyOK = anyOK || r
				allOK = allOK && r
			}
			if (k == "$and" && !allOK) || (k == "$or" && !anyOK) || (k == "$nor" && anyOK) {
				return false, nil
			}
			continue
		}
		vals, exists := getPath(doc, k)
		ok, err := matchField(vals, exists, cond)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

func isOperatorDoc(m map[string]any) bool {
	if len(m) == 0 {
		return false
	}
	for k := range m {
		if !strings.HasPrefix(k, "$") {
			return false
		}
	}
	return true
}

func matchField(vals []any, exists bool, cond any) (bool, error) {
	cm, isMap := cond.(map[string]any)
	if !isMap || !isOperatorDoc(cm) {
		// equality (with array containment); nil matches missing
		if cond == nil {
			if !exists {
				return true, nil
			}
			for _, v := range vals {
				if v == nil {
					return true, nil
				}
			}
			return false, nil
		}
		for _, v := range candidates(vals) {
			if equal(v, cond) {
				return true, nil
			}
		}
		return false, nil
	}
	for op, arg := range cm {
		var ok bool
		switch op {
		case "$eq":
			r, err := matchField(vals, exists, arg)
			if err != nil {
				return false, err
			}
			ok = r
		case "$ne":
			r, err := matchField(vals, exists, arg)
			if err != nil {
				return false, err
			}
			ok = !r
		case "$gt", "$gte", "$lt", "$lte":
			for _, v := range candidates(vals) {
				c, comparable := compare(v, arg)
				if !comparable {
					continue
				}
				if (op == "$gt" && c > 0) || (op == "$gte" && c >= 0) || (op == "$lt" && c < 0) || (op == "$lte" && c <= 0) {
					ok = true
					break
				}
			}
		case "$in", "$nin":
			list, isList := arg.([]any)
			if !isList {
				return false, fmt.Errorf("%s needs an array", op)
			}
			found := false
			for _, want := range list {
				if r, _ := matchField(vals, exists, want); r {
					found = true
					break
				}
			}
			ok = found == (op == "$in")
		case "$exists":
			want, _ := arg.(bool)
			ok = exists == want
		case "$regex":
			pat, _ := arg.(string)
			flags, _ := cm["$options"].(string)
			if strings.Contains(flags, "i") {
				pat = "(?i)" + pat
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				return false, err
			}
			for _, v := range candidates(vals) {
				if s, isStr := v.(string); isStr && re.MatchString(s) {
					ok = true
					break
				}
			}
		case "$options":
			ok = true
		case "$size":
			n, _ := arg.(float64)
			for _, v := range vals {
				if a, isArr := v.([]any); isArr && float64(len(a)) == n {
					ok = true
				}
			}
		case "$all":
			list, _ := arg.([]any)
			ok = true
			for _, want := range list {
				if r, _ := matchField(vals, exists, want); !r {
					ok = false
					break
				}
			}
		case "$elemMatch":
			sub, _ := arg.(map[string]any)
			for _, v := range vals {
				arr, isArr := v.([]any)
				if !isArr {
					continue
				}
				for _, el := range arr {
					if em, isDoc := el.(map[string]any); isDoc {
						if r, err := matches(em, sub); err == nil && r {
							ok = true
							break
						}
					} else if r, _ := matchField([]any{el}, true, sub); r {
						ok = true
						break
					}
				}
			}
		case "$not":
			r, err := matchField(vals, exists, arg)
			if err != nil {
				return false, err
			}
			ok = !r
		default:
			return false, fmt.Errorf("memory datastore: unsupported operator %s", op)
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// sortDocs orders documents by the given fields (missing sorts first, like MongoDB).
func sortDocs(docs []map[string]any, fields []SortField) {
	sort.SliceStable(docs, func(i, j int) bool {
		for _, f := range fields {
			a := firstOrNil(docs[i], f.Field)
			b := firstOrNil(docs[j], f.Field)
			c, ok := compare(a, b)
			if !ok {
				c = typeRank(a) - typeRank(b)
			}
			if c == 0 {
				continue
			}
			if f.Desc {
				return c > 0
			}
			return c < 0
		}
		return false
	})
}

func firstOrNil(doc map[string]any, path string) any {
	v, ok := getPath(doc, path)
	if !ok || len(v) == 0 {
		return nil
	}
	return v[0]
}

// ---- updates ----

func setPath(doc map[string]any, path string, val any) {
	parts := strings.Split(path, ".")
	cur := doc
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = val
}

func unsetPath(doc map[string]any, path string) {
	parts := strings.Split(path, ".")
	cur := doc
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
	delete(cur, parts[len(parts)-1])
}

// applyUpdate applies $set/$unset/$inc/$push/$pull/$addToSet/$setOnInsert/$max/$min.
func applyUpdate(doc map[string]any, update map[string]any, inserting bool) error {
	for op, body := range update {
		fields, ok := body.(map[string]any)
		if !ok {
			return fmt.Errorf("update %s needs a document", op)
		}
		for path, val := range fields {
			switch op {
			case "$set":
				setPath(doc, path, val)
			case "$setOnInsert":
				if inserting {
					setPath(doc, path, val)
				}
			case "$unset":
				unsetPath(doc, path)
			case "$inc":
				cur := firstOrNil(doc, path)
				cf, _ := cur.(float64)
				vf, _ := val.(float64)
				setPath(doc, path, cf+vf)
			case "$max", "$min":
				cur := firstOrNil(doc, path)
				c, comparable := compare(val, cur)
				if cur == nil || (comparable && ((op == "$max" && c > 0) || (op == "$min" && c < 0))) {
					setPath(doc, path, val)
				}
			case "$push", "$addToSet":
				arr, _ := firstOrNil(doc, path).([]any)
				items := []any{val}
				if m, isMap := val.(map[string]any); isMap {
					if each, hasEach := m["$each"].([]any); hasEach {
						items = each
					}
				}
				for _, it := range items {
					if op == "$addToSet" {
						dup := false
						for _, ex := range arr {
							if reflect.DeepEqual(ex, it) {
								dup = true
								break
							}
						}
						if dup {
							continue
						}
					}
					arr = append(arr, it)
				}
				if m, isMap := val.(map[string]any); isMap {
					if sl, hasSlice := m["$slice"].(float64); hasSlice && sl < 0 && len(arr) > int(-sl) {
						arr = arr[len(arr)-int(-sl):]
					}
				}
				setPath(doc, path, arr)
			case "$pull":
				arr, _ := firstOrNil(doc, path).([]any)
				var kept []any
				for _, el := range arr {
					remove := false
					if cm, isDoc := val.(map[string]any); isDoc {
						if em, elDoc := el.(map[string]any); elDoc && !isOperatorDoc(cm) {
							remove, _ = matches(em, cm)
						} else {
							remove, _ = matchField([]any{el}, true, cm)
						}
					} else {
						remove = equal(el, val)
					}
					if !remove {
						kept = append(kept, el)
					}
				}
				if kept == nil {
					kept = []any{}
				}
				setPath(doc, path, kept)
			default:
				return fmt.Errorf("memory datastore: unsupported update operator %s", op)
			}
		}
	}
	return nil
}

// round keeps float noise out of $inc results on money stored as integers.
func round(f float64) float64 { return math.Round(f*1e6) / 1e6 }
