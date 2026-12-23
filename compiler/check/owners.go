package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Persistent trie indexed by lexical stack slot. A branch shares all
// unchanged subtrees. A block exit cuts off a suffix, even for a jump
// across many blocks. Internal nodes summarize the states below them.
type owners struct {
	left, right *owners
	flags       uint8
	last        int32 // latest line that ended a still-known owner
}

const (
	live uint8 = 1 << iota
	ended
	uncertain
	mixed // a leaf still has evidence from more than one incoming path
)

var liveOwner = &owners{flags: live}
var unknownOwner = &owners{flags: uncertain}

// At a failed exit check on ?, only live owners become unknown (26.5).
// A later ? skips entire subtrees until they acquire another live owner.
func (s *owners) forgetLive() *owners {
	if !s.has(live) {
		return s
	}
	if s == liveOwner {
		return unknownOwner
	}
	return s.branch(s.left.forgetLive(), s.right.forgetLive())
}

func (s *owners) has(flag uint8) bool { return s != nil && s.flags&flag != 0 }

func (s *owners) branch(l, r *owners) *owners {
	if l == nil && r == nil {
		return nil
	}
	if s != nil && s.left == l && s.right == r {
		return s
	}
	n := &owners{left: l, right: r}
	if l != nil {
		n.flags |= l.flags
		n.last = l.last
	}
	if r != nil {
		n.flags |= r.flags
		n.last = max(n.last, r.last)
	}
	return n
}

// A nil state removes this and all higher slots.
func (s *owners) set(id, depth int, state *owners) *owners {
	if state == nil && (s == nil || id == 0) {
		return nil
	}
	if depth == 0 {
		return state
	}
	var l, r *owners
	if s != nil {
		l, r = s.left, s.right
	}
	half := 1 << (depth - 1)
	if id < half {
		l = l.set(id, depth-1, state)
		if state == nil {
			r = nil
		}
	} else {
		r = r.set(id-half, depth-1, state)
	}
	return s.branch(l, r)
}

func (s *owners) get(id, depth int) uint8 {
	for depth > 0 {
		depth--
		if id&(1<<depth) == 0 {
			s = s.left
		} else {
			s = s.right
		}
	}
	return s.flags
}

// Keep known evidence even beside an unknown until ALL arms have
// contributed. Only then does unknown absorb the other states (26.5).
func mergeOwners(a, b, entry *owners, line int32) *owners {
	if a == b {
		return a
	}
	// In a long else-if chain the tail can accumulate many unknowns.
	// If the then side is unchanged and the tail has no new known
	// moves here, only unknowns can differ. Keep the whole tail.
	if a == entry && b.last < line {
		return b
	}
	if a.left == nil && a.right == nil {
		if a.flags == b.flags {
			return a
		}
		return &owners{flags: a.flags | b.flags | mixed}
	}
	var l, r *owners
	if entry != nil {
		l, r = entry.left, entry.right
	}
	return a.branch(mergeOwners(a.left, b.left, l, line), mergeOwners(a.right, b.right, r, line))
}

func (f *flowCheck) settle(s *owners, at lexer.Position) *owners {
	if !s.has(mixed) {
		return s
	}
	if s.left == nil && s.right == nil {
		if s.has(live) && s.has(ended) {
			f.errorWithHelp(at, "E5015", "resource ownership differs between paths", "End it on every path, or on none.")
		}
		return unknownOwner
	}
	return s.branch(f.settle(s.left, at), f.settle(s.right, at))
}

// Only changes to the header can poison a loop exit. The body itself
// was checked with the original header, including its condition.
func loopExit(entry, head, exit *owners) *owners {
	if entry == head || exit == nil {
		return exit
	}
	if head == unknownOwner {
		return head
	}
	return exit.branch(loopExit(entry.left, head.left, exit.left), loopExit(entry.right, head.right, exit.right))
}

func (f *flowCheck) owner(path *flowPath, name *lexer.Token) {
	if !path.reachable {
		return
	}
	if f.slots == nil {
		f.slots = make(map[*lexer.Token]int)
		f.pinned = make(map[int]bool)
	}
	f.slots[name] = f.top
	path.owners = path.owners.set(f.top, f.ownerDepth, liveOwner)
	f.top++
}

func (f *flowCheck) useOwner(path *flowPath, n *ast.Name) {
	if moving(n) {
		f.muts = append(f.muts, ast.Argument{Value: n})
	}
	id, ok := f.slots[f.placeRoot(n)]
	if !ok || !path.reachable {
		return
	} // lent parameter
	state := path.owners.get(id, f.ownerDepth)
	if state == uncertain {
		return
	}
	scheduled, pinned := f.pinned[id]
	if state == ended && !scheduled || moving(n) && pinned {
		f.error(n.Position(), "E5013", "resource already moved or reserved by defer")
		path.owners = path.owners.set(id, f.ownerDepth, unknownOwner)
		return
	}
	if moving(n) {
		path.owners = path.owners.set(id, f.ownerDepth, &owners{flags: ended, last: n.Position().Line})
	}
	// A scheduled move counts as ended on every exit. Until this lexical
	// scope ends, the pin still permits reads and prevents another move.
	if f.deferring && !pinned {
		f.pinned[id] = moving(n)
		f.pins = append(f.pins, id)
	}
}

func (f *flowCheck) leave(path flowPath, mark int, at lexer.Position) flowPath {
	if !path.reachable || mark == f.top {
		return path
	}
	s := path.owners
	path.owners = s.set(mark, f.ownerDepth, nil)
	for depth := f.ownerDepth; mark > 0 && s != nil; {
		depth--
		half := 1 << depth
		if mark < half {
			if s.right.has(live) {
				break
			}
			s = s.left
		} else {
			mark -= half
			s = s.right
		}
	}
	if s.has(live) {
		f.errorWithHelp(at, "E5014", "resource still owned on exit", "End it on this path too, or write `defer` with the call that ends it after the declaration.")
	}
	return path
}
