package cast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// PeekOptions choose a part of a kept result: the value at Path (dots
// between keys and indexes, as in "items.3.name" or "items[3].name"),
// then Limit items, keys or characters from Offset.
type PeekOptions struct {
	Handle string `json:"handle"`
	Path   string `json:"path,omitempty"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// Peek reads a part of a JSON document. Arrays give items, objects give
// entries by sorted key, strings give characters; each with the length
// of the whole so code can page through it.
func Peek(data []byte, o PeekOptions) (string, error) {
	v, err := decode(data)
	if err != nil {
		return "", err
	}
	v, err = at(v, o.Path)
	if err != nil {
		return "", err
	}
	if o.Offset < 0 || o.Limit < 0 {
		return "", fmt.Errorf("cast.peek: offset and limit must not be negative")
	}
	page := func(n, limit int) (int, int) {
		if o.Limit > 0 {
			limit = o.Limit
		}
		from := min(o.Offset, n)
		return from, min(n, from+limit)
	}
	out := map[string]any{"path": o.Path, "type": kind(v)}
	switch x := v.(type) {
	case []any:
		from, to := page(len(x), 10)
		out["length"], out["offset"], out["items"] = len(x), from, x[from:to]
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		from, to := page(len(keys), 20)
		entries := make(map[string]any, to-from)
		for _, k := range keys[from:to] {
			entries[k] = x[k]
		}
		out["length"], out["offset"], out["keys"], out["entries"] = len(keys), from, keys[from:to], entries
	case string:
		r := []rune(x)
		from, to := page(len(r), 2000)
		out["length"], out["offset"], out["value"] = len(r), from, string(r[from:to])
	default:
		out["value"] = x
	}
	raw, err := json.Marshal(out)
	return string(raw), err
}

func decode(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("kept result is not JSON: %w", err)
	}
	return v, nil
}

func at(v any, path string) (any, error) {
	path = strings.NewReplacer("[", ".", "]", "").Replace(path)
	var walked []string
	for _, part := range strings.Split(path, ".") {
		if part == "" {
			continue
		}
		walked = append(walked, part)
		switch x := v.(type) {
		case map[string]any:
			next, ok := x[part]
			if !ok {
				return nil, fmt.Errorf("cast.peek: no key %q at %s", part, strings.Join(walked[:len(walked)-1], "."))
			}
			v = next
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(x) {
				return nil, fmt.Errorf("cast.peek: no index %s in an array of %d at %s", part, len(x), strings.Join(walked[:len(walked)-1], "."))
			}
			v = x[i]
		default:
			return nil, fmt.Errorf("cast.peek: %s is a %s, not an object or array", strings.Join(walked[:len(walked)-1], "."), kind(v))
		}
	}
	return v, nil
}

func kind(v any) string {
	switch v.(type) {
	case []any:
		return "array"
	case map[string]any:
		return "object"
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "boolean"
	}
	return "null"
}

// Shape sums up a JSON value in a line: lengths of arrays, the keys and
// types of objects, judged by the first item of each array.
func Shape(data []byte) string {
	v, err := decode(data)
	if err != nil {
		return "not JSON"
	}
	s := shape(v, 0)
	if len(s) > 400 {
		s = cut(s, 400) + "…"
	}
	return s
}

func shape(v any, depth int) string {
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return "array(0)"
		}
		if depth >= 3 {
			return fmt.Sprintf("array(%d)", len(x))
		}
		return fmt.Sprintf("array(%d) of %s", len(x), shape(x[0], depth+1))
	case map[string]any:
		if depth >= 3 {
			return fmt.Sprintf("object(%d keys)", len(x))
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for i, k := range keys {
			if i == 12 {
				parts = append(parts, fmt.Sprintf("… %d more", len(keys)-i))
				break
			}
			parts = append(parts, k+": "+shape(x[k], depth+1))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case string:
		if len(x) > 200 {
			return fmt.Sprintf("string(%d)", len([]rune(x)))
		}
	}
	return kind(v)
}
