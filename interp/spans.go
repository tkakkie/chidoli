package interp

// spanNode is a node of a treap of the byte spans [start, end) that pending
// borrows hold in one memory, ordered by start, then end. Equal spans share a
// node and count. maxEnd is the largest end in the node's subtree, so a query
// for an overlapping span follows one path from the root. Adding, removing
// and querying take expected logarithmic time and move no other span, in
// whatever order the spans come.
type spanNode struct {
	start, end  int64
	count       int
	prio        uint64
	maxEnd      int64
	left, right *spanNode
}

func spanLess(aStart, aEnd, bStart, bEnd int64) bool {
	return aStart < bStart || (aStart == bStart && aEnd < bEnd)
}

func (n *spanNode) fix() {
	n.maxEnd = n.end
	if n.left != nil && n.left.maxEnd > n.maxEnd {
		n.maxEnd = n.left.maxEnd
	}
	if n.right != nil && n.right.maxEnd > n.maxEnd {
		n.maxEnd = n.right.maxEnd
	}
}

// spanInsert adds [start, end) to the tree n with priority prio and returns
// the new root. steps counts the nodes visited.
func spanInsert(n *spanNode, start, end int64, prio uint64, steps *uint64) *spanNode {
	*steps++
	if n == nil {
		return &spanNode{start: start, end: end, count: 1, prio: prio, maxEnd: end}
	}
	switch {
	case start == n.start && end == n.end:
		n.count++
		return n
	case spanLess(start, end, n.start, n.end):
		n.left = spanInsert(n.left, start, end, prio, steps)
		if n.left.prio > n.prio {
			l := n.left
			n.left = l.right
			n.fix()
			l.right = n
			n = l
		}
	default:
		n.right = spanInsert(n.right, start, end, prio, steps)
		if n.right.prio > n.prio {
			r := n.right
			n.right = r.left
			n.fix()
			r.left = n
			n = r
		}
	}
	n.fix()
	return n
}

// spanRemove removes one [start, end) from the tree n and returns the new
// root. steps counts the nodes visited.
func spanRemove(n *spanNode, start, end int64, steps *uint64) *spanNode {
	*steps++
	switch {
	case n == nil:
		internalf("ended borrow of bytes %d to %d is not pending", start, end)
		return nil
	case start == n.start && end == n.end:
		if n.count > 1 {
			n.count--
			return n
		}
		return spanMerge(n.left, n.right, steps)
	case spanLess(start, end, n.start, n.end):
		n.left = spanRemove(n.left, start, end, steps)
	default:
		n.right = spanRemove(n.right, start, end, steps)
	}
	n.fix()
	return n
}

// spanMerge joins the trees a and b, where every span of a orders before
// every span of b, and returns the new root.
func spanMerge(a, b *spanNode, steps *uint64) *spanNode {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	*steps++
	if a.prio > b.prio {
		a.right = spanMerge(a.right, b, steps)
		a.fix()
		return a
	}
	b.left = spanMerge(a, b.left, steps)
	b.fix()
	return b
}

// spanOverlaps reports whether a span of the tree n overlaps [start, end),
// which is not empty. checks counts the nodes visited.
func spanOverlaps(n *spanNode, start, end int64, checks *uint64) bool {
	for n != nil {
		*checks++
		if n.start >= end {
			// n and its right subtree begin at or after end.
			n = n.left
			continue
		}
		// n and its left subtree begin before end.
		if n.end > start || (n.left != nil && n.left.maxEnd > start) {
			return true
		}
		n = n.right
	}
	return false
}

// nextPrio returns the next priority of a deterministic sequence
// (splitmix64), so that runs are repeatable.
func (idx *borrowIndex) nextPrio() uint64 {
	idx.seed += 0x9E3779B97F4A7C15
	z := idx.seed
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}
