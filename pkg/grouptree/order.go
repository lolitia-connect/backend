package grouptree

import (
	"cmp"
	"math"
	"slices"
)

// Position keeps the system outlets fixed around sortable proxy groups.
func Position(builtin string, position int) int {
	switch builtin {
	case "auto":
		return math.MinInt
	case "direct":
		return math.MinInt + 1
	case "proxy":
		return math.MinInt + 2
	case "final":
		return math.MaxInt
	default:
		return position
	}
}

// Order keeps each sibling's subtree together. Definitions use parent-first
// order; first-match clients need descendants' rules before their ancestors'.
func Order[T any](items []T, key func(T) (int64, *int64, int), childrenFirst bool) []T {
	ordered := slices.Clone(items)
	slices.SortFunc(ordered, func(a, b T) int {
		aID, _, aSort := key(a)
		bID, _, bSort := key(b)
		return cmp.Or(cmp.Compare(aSort, bSort), cmp.Compare(aID, bID))
	})
	present := make(map[int64]bool, len(items))
	for _, item := range ordered {
		id, _, _ := key(item)
		present[id] = true
	}
	children := make(map[int64][]T)
	var roots []T
	for _, item := range ordered {
		_, parent, _ := key(item)
		if parent == nil || !present[*parent] {
			roots = append(roots, item)
		} else {
			children[*parent] = append(children[*parent], item)
		}
	}
	result := make([]T, 0, len(items))
	seen := make(map[int64]bool, len(items))
	var visit func(T)
	visit = func(item T) {
		id, _, _ := key(item)
		if seen[id] {
			return
		}
		seen[id] = true
		if !childrenFirst {
			result = append(result, item)
		}
		for _, child := range children[id] {
			visit(child)
		}
		if childrenFirst {
			result = append(result, item)
		}
	}
	for _, root := range roots {
		visit(root)
	}
	// Include historical cycles once, even when their component has no root.
	if len(result) < len(items) {
		for _, item := range ordered {
			visit(item)
		}
	}
	return result
}
