package storage

import (
	"sort"
	"strings"
)

// childFor returns the index of the child whose range holds key
func childFor(n *node, key string) int {
	i := sort.Search(len(n.keys), func(i int) bool { return n.keys[i] > key }) - 1
	if i < 0 {
		i = 0
	}
	return i
}

// treeGet finds key in the tree under root
func (p *pager) treeGet(root pgid, key string) (item, bool, error) {
	id := root
	for id != 0 {
		n, err := p.read(id)
		if err != nil {
			return item{}, false, err
		}
		if !n.leaf {
			id = n.kids[childFor(n, key)]
			continue
		}
		i := sort.SearchStrings(n.keys, key)
		if i < len(n.keys) && n.keys[i] == key {
			return item{key: key, val: n.vals[i], expires: n.exps[i]}, true, nil
		}
		return item{}, false, nil
	}
	return item{}, false, nil
}

// treeWalk calls fn for every entry from start on that has prefix, in order,
// until fn returns false
func (p *pager) treeWalk(root pgid, start, prefix string, fn func(it item) bool) error {
	if root == 0 {
		return nil
	}
	_, err := p.walk(root, start, prefix, fn)
	return err
}

func (p *pager) walk(id pgid, start, prefix string, fn func(it item) bool) (bool, error) {
	n, err := p.read(id)
	if err != nil {
		return false, err
	}
	if n.leaf {
		for i := sort.SearchStrings(n.keys, start); i < len(n.keys); i++ {
			if !strings.HasPrefix(n.keys[i], prefix) {
				return false, nil
			}
			if !fn(item{key: n.keys[i], val: n.vals[i], expires: n.exps[i]}) {
				return false, nil
			}
		}
		return true, nil
	}
	for i := childFor(n, start); i < len(n.kids); i++ {
		if i > 0 && n.keys[i] > prefix && !strings.HasPrefix(n.keys[i], prefix) {
			return false, nil
		}
		more, err := p.walk(n.kids[i], start, prefix, fn)
		if err != nil || !more {
			return false, err
		}
	}
	return true, nil
}

// checkpoint writing

type ref struct {
	key string
	id  pgid
}

type writer struct {
	p       *pager
	freed   []pgid
	now     int64
	dropped int // expired entries removed from leaves
}

func (w *writer) free(id pgid, pages int) {
	for i := 0; i < pages; i++ {
		w.freed = append(w.freed, id+pgid(i))
	}
	w.p.forget(id)
}

// apply merges sorted ops into the subtree at id and returns the nodes that
// replace it (none when it ends up empty)
func (w *writer) apply(id pgid, ops []item) ([]ref, error) {
	if id == 0 {
		return w.writeLeaves(mergeLeaf(&node{leaf: true}, ops, w))
	}
	n, err := w.p.read(id)
	if err != nil {
		return nil, err
	}
	w.free(id, n.pages)
	if n.leaf {
		return w.writeLeaves(mergeLeaf(n, ops, w))
	}
	var out []ref
	j := 0
	for i := range n.kids {
		end := len(ops)
		if i+1 < len(n.kids) {
			sep := n.keys[i+1]
			end = j + sort.Search(len(ops)-j, func(x int) bool { return ops[j+x].key >= sep })
		}
		if end == j {
			out = append(out, ref{n.keys[i], n.kids[i]})
			continue
		}
		refs, err := w.apply(n.kids[i], ops[j:end])
		if err != nil {
			return nil, err
		}
		if len(refs) > 0 {
			refs[0].key = n.keys[i]
		}
		out = append(out, refs...)
		j = end
	}
	return w.writeBranches(out)
}

func mergeLeaf(n *node, ops []item, w *writer) *node {
	m := &node{leaf: true}
	size := len(n.keys) + len(ops)
	m.keys = make([]string, 0, size)
	m.vals = make([][]byte, 0, size)
	m.exps = make([]int64, 0, size)
	add := func(k string, v []byte, exp int64) {
		m.keys = append(m.keys, k)
		m.vals = append(m.vals, v)
		m.exps = append(m.exps, exp)
	}
	i, j := 0, 0
	for i < len(n.keys) || j < len(ops) {
		switch {
		case j >= len(ops) || (i < len(n.keys) && n.keys[i] < ops[j].key):
			if exp := n.exps[i]; exp != 0 && exp <= w.now {
				w.dropped++
			} else {
				add(n.keys[i], n.vals[i], n.exps[i])
			}
			i++
		default:
			if i < len(n.keys) && n.keys[i] == ops[j].key {
				i++
			}
			if !ops[j].del {
				add(ops[j].key, ops[j].val, ops[j].expires)
			}
			j++
		}
	}
	return m
}

const fill = pageSize - hdrSize

func entrySize(n *node, i int) int {
	if n.leaf {
		return len(n.keys[i]) + len(n.vals[i]) + 3*binaryLen
	}
	return len(n.keys[i]) + 2*binaryLen
}

const binaryLen = 10

// split cuts n into nodes of about one page each
func split(n *node) []*node {
	var out []*node
	cur := &node{leaf: n.leaf}
	size := 0
	for i := range n.keys {
		s := entrySize(n, i)
		if len(cur.keys) > 0 && size+s > fill {
			out = append(out, cur)
			cur, size = &node{leaf: n.leaf}, 0
		}
		cur.keys = append(cur.keys, n.keys[i])
		if n.leaf {
			cur.vals = append(cur.vals, n.vals[i])
			cur.exps = append(cur.exps, n.exps[i])
		} else {
			cur.kids = append(cur.kids, n.kids[i])
		}
		size += s
	}
	if len(cur.keys) > 0 {
		out = append(out, cur)
	}
	return out
}

func (w *writer) writeNode(n *node) (ref, error) {
	b := encodeNode(n)
	n.pages = len(b) / pageSize
	id := w.p.alloc(n.pages)
	if err := w.p.write(id, b); err != nil {
		return ref{}, err
	}
	w.p.remember(id, n, int64(len(b)))
	return ref{n.keys[0], id}, nil
}

func (w *writer) writeLeaves(n *node) ([]ref, error) {
	var out []ref
	for _, part := range split(n) {
		r, err := w.writeNode(part)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (w *writer) writeBranches(refs []ref) ([]ref, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	n := &node{}
	for _, r := range refs {
		n.keys = append(n.keys, r.key)
		n.kids = append(n.kids, r.id)
	}
	var out []ref
	for _, part := range split(n) {
		r, err := w.writeNode(part)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// applyRoot merges ops into the tree and returns the new root
func (w *writer) applyRoot(root pgid, ops []item) (pgid, error) {
	if len(ops) == 0 {
		return root, nil
	}
	refs, err := w.apply(root, ops)
	if err != nil {
		return 0, err
	}
	for len(refs) > 1 {
		refs[0].key = ""
		if refs, err = w.writeBranches(refs); err != nil {
			return 0, err
		}
	}
	if len(refs) == 0 {
		return 0, nil
	}
	id := refs[0].id
	// a branch with one child is not needed
	for {
		n, err := w.p.read(id)
		if err != nil {
			return 0, err
		}
		if n.leaf || len(n.kids) > 1 {
			break
		}
		w.free(id, n.pages)
		id = n.kids[0]
	}
	return id, nil
}
