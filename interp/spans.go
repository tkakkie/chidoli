package interp

// spanNode is a node of an AVL tree of the byte spans [start, end) that
// pending borrows hold in one memory, ordered by start, then end. Equal spans
// share a node and count. maxEnd is the largest end in the node's subtree, so
// a query for an overlapping span follows one path from the root. The tree's
// height stays logarithmic whatever the order of the spans, so adding,
// removing and querying take logarithmic time and move no other span.
type spanNode struct {
	start, end  int64
	count       int
	height      int
	maxEnd      int64
	left, right *spanNode
}

func spanLess(aStart, aEnd, bStart, bEnd int64) bool {
	return aStart < bStart || (aStart == bStart && aEnd < bEnd)
}

func spanHeight(n *spanNode) int {
	if n == nil {
		return 0
	}
	return n.height
}

func (n *spanNode) fix() {
	n.height = 1 + max(spanHeight(n.left), spanHeight(n.right))
	n.maxEnd = n.end
	if n.left != nil && n.left.maxEnd > n.maxEnd {
		n.maxEnd = n.left.maxEnd
	}
	if n.right != nil && n.right.maxEnd > n.maxEnd {
		n.maxEnd = n.right.maxEnd
	}
}

func spanRotateRight(n *spanNode) *spanNode {
	l := n.left
	n.left = l.right
	n.fix()
	l.right = n
	l.fix()
	return l
}

func spanRotateLeft(n *spanNode) *spanNode {
	r := n.right
	n.right = r.left
	n.fix()
	r.left = n
	r.fix()
	return r
}

// spanBalance restores the AVL balance of n, whose subtrees are balanced and
// differ in height by at most two, and returns the new root.
func spanBalance(n *spanNode) *spanNode {
	n.fix()
	switch diff := spanHeight(n.left) - spanHeight(n.right); {
	case diff > 1:
		if spanHeight(n.left.left) < spanHeight(n.left.right) {
			n.left = spanRotateLeft(n.left)
		}
		return spanRotateRight(n)
	case diff < -1:
		if spanHeight(n.right.right) < spanHeight(n.right.left) {
			n.right = spanRotateRight(n.right)
		}
		return spanRotateLeft(n)
	}
	return n
}

// spanInsert adds [start, end) to the tree n and returns the new root. steps
// counts the nodes visited.
func spanInsert(n *spanNode, start, end int64, steps *uint64) *spanNode {
	*steps++
	switch {
	case n == nil:
		return &spanNode{start: start, end: end, count: 1, height: 1, maxEnd: end}
	case start == n.start && end == n.end:
		n.count++
		return n
	case spanLess(start, end, n.start, n.end):
		n.left = spanInsert(n.left, start, end, steps)
	default:
		n.right = spanInsert(n.right, start, end, steps)
	}
	return spanBalance(n)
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
		if n.left == nil {
			return n.right
		}
		if n.right == nil {
			return n.left
		}
		right, m := spanRemoveMin(n.right, steps)
		m.left, m.right = n.left, right
		return spanBalance(m)
	case spanLess(start, end, n.start, n.end):
		n.left = spanRemove(n.left, start, end, steps)
	default:
		n.right = spanRemove(n.right, start, end, steps)
	}
	return spanBalance(n)
}

// spanRemoveMin detaches the first node of the tree n and returns the rest
// and that node.
func spanRemoveMin(n *spanNode, steps *uint64) (*spanNode, *spanNode) {
	*steps++
	if n.left == nil {
		return n.right, n
	}
	var m *spanNode
	n.left, m = spanRemoveMin(n.left, steps)
	return spanBalance(n), m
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
