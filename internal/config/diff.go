package config

import (
	"fmt"
	"sort"
)

// A Change is one setting that differs between two configurations.
type Change struct {
	// Field is the path of the setting, such as "api.refresh_seconds" or
	// "stations[1].routes[0].line".
	Field string `json:"field"`
	// Before and After hold a string, int, float64, bool or nil. A setting
	// that exists on one side only is nil on the other.
	Before any `json:"before"`
	After  any `json:"after"`
}

// Diff lists the settings in which after differs from before, sorted by
// field path. A nil configuration counts as empty, so that every setting of
// the other side is listed.
func Diff(before, after *Config) []Change {
	var old, updated node
	if before != nil {
		old = before.tree()
	}
	if after != nil {
		updated = after.tree()
	}
	return diff(old, updated)
}

func diff(before, after node) []Change {
	old, updated := make(map[string]node), make(map[string]node)
	flatten(old, before, "")
	flatten(updated, after, "")
	fields := make([]string, 0, len(old)+len(updated))
	for field := range old {
		fields = append(fields, field)
	}
	for field := range updated {
		if _, ok := old[field]; !ok {
			fields = append(fields, field)
		}
	}
	sort.Strings(fields)
	// Not nil: the list is encoded as JSON, where it must read [] if empty.
	changes := []Change{}
	for _, field := range fields {
		oldValue, inOld := old[field]
		newValue, inNew := updated[field]
		if inOld && inNew && equal(oldValue, newValue) {
			continue
		}
		changes = append(changes, Change{Field: field, Before: oldValue.plain(), After: newValue.plain()})
	}
	return changes
}

// flatten records every scalar of n under its path. Empty lists and objects
// leave no trace.
func flatten(into map[string]node, n node, path string) {
	switch n.kind {
	case kindObject:
		for _, m := range n.members {
			child := m.key
			if path != "" {
				child = path + "." + m.key
			}
			flatten(into, m.value, child)
		}
	case kindList:
		for i, item := range n.items {
			flatten(into, item, fmt.Sprintf("%s[%d]", path, i))
		}
	default:
		if path != "" {
			into[path] = n
		}
	}
}

// equal compares two scalars. Numbers are equal by value, so 8 equals 8.0.
func equal(a, b node) bool {
	numeric := func(n node) bool { return n.kind == kindInt || n.kind == kindFloat }
	if numeric(a) && numeric(b) {
		x, errX := a.number()
		y, errY := b.number()
		return errX == nil && errY == nil && x == y
	}
	return a.kind == b.kind && a.boolean == b.boolean && a.text == b.text
}
