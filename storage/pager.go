package storage

import (
	"container/list"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"sort"
	"sync"
)

// data.db layout
//
// The file is a sequence of 4 KiB pages. Pages 0 and 1 hold two copies of the
// meta record; the one with a valid checksum and the highest txid wins, so a
// crash while writing one of them leaves the other intact. Every other page
// belongs to a node of the B+tree or to the freelist. A node that does not fit
// in one page spans several pages in a row.
//
// The tree is copy-on-write: a checkpoint never overwrites a page the last
// committed meta points to. It writes changed nodes to free pages, then flips
// the meta. Old pages are only reused once no snapshot can still read them.

const (
	pageSize   = 4096
	dataName   = "data.db"
	fileMagic  = "DUODBPG1"
	fileFormat = 1
	hdrSize    = 20 // kind, 3 unused, count u32, pages u32, used bytes u32, crc u32
)

type pgid uint64

const (
	kindLeaf   byte = 1
	kindBranch byte = 2
	kindFree   byte = 3
)

var errBadPage = errors.New("storage: data.db is damaged (page checksum mismatch)")

// node is a decoded tree page. Nodes in the cache are shared, never change them
type node struct {
	leaf  bool
	keys  []string
	vals  [][]byte // leaf
	exps  []int64  // leaf
	kids  []pgid   // branch; keys[i] is the lowest key under kids[i]
	pages int      // pages the node takes on disk
}

func (n *node) bytes() int {
	s := hdrSize
	for i, k := range n.keys {
		s += len(k) + 2*binary.MaxVarintLen32
		if n.leaf {
			s += len(n.vals[i]) + binary.MaxVarintLen64
		} else {
			s += binary.MaxVarintLen64
		}
	}
	return s
}

func encodeNode(n *node) []byte {
	b := make([]byte, hdrSize, n.bytes())
	if n.leaf {
		b[0] = kindLeaf
	} else {
		b[0] = kindBranch
	}
	binary.LittleEndian.PutUint32(b[4:], uint32(len(n.keys)))
	for i, k := range n.keys {
		b = binary.AppendUvarint(b, uint64(len(k)))
		b = append(b, k...)
		if n.leaf {
			b = binary.AppendUvarint(b, uint64(len(n.vals[i])))
			b = append(b, n.vals[i]...)
			b = binary.AppendVarint(b, n.exps[i])
		} else {
			b = binary.AppendUvarint(b, uint64(n.kids[i]))
		}
	}
	return seal(b)
}

// seal pads b to whole pages and fills in the page count, length and checksum
func seal(b []byte) []byte {
	pages := (len(b) + pageSize - 1) / pageSize
	out := make([]byte, pages*pageSize)
	copy(out, b)
	binary.LittleEndian.PutUint32(out[8:], uint32(pages))
	binary.LittleEndian.PutUint32(out[12:], uint32(len(b)))
	binary.LittleEndian.PutUint32(out[16:], 0)
	binary.LittleEndian.PutUint32(out[16:], crc32.ChecksumIEEE(out[:len(b)]))
	return out
}

func decodeNode(b []byte) (*node, error) {
	used, err := checkPage(b)
	if err != nil {
		return nil, err
	}
	n := &node{pages: len(b) / pageSize}
	switch b[0] {
	case kindLeaf:
		n.leaf = true
	case kindBranch:
	default:
		return nil, errBadPage
	}
	cnt := int(binary.LittleEndian.Uint32(b[4:]))
	p := b[hdrSize:used]
	n.keys = make([]string, cnt)
	if n.leaf {
		n.vals = make([][]byte, cnt)
		n.exps = make([]int64, cnt)
	} else {
		n.kids = make([]pgid, cnt)
	}
	read := func() ([]byte, bool) {
		l, k := binary.Uvarint(p)
		if k <= 0 || uint64(len(p)-k) < l {
			return nil, false
		}
		v := p[k : k+int(l)]
		p = p[k+int(l):]
		return v, true
	}
	for i := 0; i < cnt; i++ {
		k, ok := read()
		if !ok {
			return nil, errBadPage
		}
		n.keys[i] = string(k)
		if n.leaf {
			v, ok := read()
			if !ok {
				return nil, errBadPage
			}
			n.vals[i] = append([]byte(nil), v...)
			x, k := binary.Varint(p)
			if k <= 0 {
				return nil, errBadPage
			}
			n.exps[i], p = x, p[k:]
		} else {
			x, k := binary.Uvarint(p)
			if k <= 0 {
				return nil, errBadPage
			}
			n.kids[i], p = pgid(x), p[k:]
		}
	}
	return n, nil
}

// checkPage verifies the checksum and returns how many bytes are in use
func checkPage(b []byte) (int, error) {
	if len(b) < pageSize {
		return 0, errBadPage
	}
	pages := int(binary.LittleEndian.Uint32(b[8:]))
	used := int(binary.LittleEndian.Uint32(b[12:]))
	if pages*pageSize != len(b) || used < hdrSize || used > len(b) {
		return 0, errBadPage
	}
	want := binary.LittleEndian.Uint32(b[16:])
	h := crc32.NewIEEE()
	h.Write(b[:16])
	h.Write([]byte{0, 0, 0, 0})
	h.Write(b[20:used])
	if h.Sum32() != want {
		return 0, errBadPage
	}
	return used, nil
}

type meta struct {
	root     pgid
	freelist pgid
	npages   uint64
	txid     uint64
	keys     uint64
}

func (m meta) encode() []byte {
	b := make([]byte, pageSize)
	copy(b, fileMagic)
	binary.LittleEndian.PutUint32(b[8:], fileFormat)
	binary.LittleEndian.PutUint32(b[12:], pageSize)
	binary.LittleEndian.PutUint64(b[16:], uint64(m.root))
	binary.LittleEndian.PutUint64(b[24:], uint64(m.freelist))
	binary.LittleEndian.PutUint64(b[32:], m.npages)
	binary.LittleEndian.PutUint64(b[40:], m.txid)
	binary.LittleEndian.PutUint64(b[48:], m.keys)
	binary.LittleEndian.PutUint32(b[56:], crc32.ChecksumIEEE(b[:56]))
	return b
}

func decodeMeta(b []byte) (meta, bool) {
	if len(b) < 60 || string(b[:8]) != fileMagic {
		return meta{}, false
	}
	if crc32.ChecksumIEEE(b[:56]) != binary.LittleEndian.Uint32(b[56:]) {
		return meta{}, false
	}
	if binary.LittleEndian.Uint32(b[8:]) != fileFormat || binary.LittleEndian.Uint32(b[12:]) != pageSize {
		return meta{}, false
	}
	return meta{
		root:     pgid(binary.LittleEndian.Uint64(b[16:])),
		freelist: pgid(binary.LittleEndian.Uint64(b[24:])),
		npages:   binary.LittleEndian.Uint64(b[32:]),
		txid:     binary.LittleEndian.Uint64(b[40:]),
		keys:     binary.LittleEndian.Uint64(b[48:]),
	}, true
}

// pager reads and writes data.db and keeps a cache of decoded nodes
type pager struct {
	f    *os.File
	meta meta

	// free pages, sorted; pending pages were freed by a checkpoint but a
	// snapshot of an older version may still read them
	free    []pgid
	pending map[uint64][]pgid
	npages  uint64

	mu       sync.Mutex
	cache    map[pgid]*list.Element
	lru      *list.List
	cacheMax int64
	cacheUse int64
}

type cached struct {
	id   pgid
	n    *node
	size int64
}

func openPager(path string, cacheBytes int64) (*pager, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	p := &pager{f: f, pending: map[uint64][]pgid{}, cache: map[pgid]*list.Element{}, lru: list.New(), cacheMax: cacheBytes}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.Size() == 0 {
		p.meta = meta{npages: 2}
		for slot := int64(0); slot < 2; slot++ {
			if _, err := f.WriteAt(p.meta.encode(), slot*pageSize); err != nil {
				f.Close()
				return nil, fmt.Errorf("storage: %w", err)
			}
		}
		if err := f.Sync(); err != nil {
			f.Close()
			return nil, err
		}
	} else {
		buf := make([]byte, pageSize)
		found := false
		for slot := int64(0); slot < 2; slot++ {
			if _, err := f.ReadAt(buf, slot*pageSize); err != nil {
				continue
			}
			if m, ok := decodeMeta(buf); ok && (!found || m.txid > p.meta.txid) {
				p.meta, found = m, true
			}
		}
		if !found {
			f.Close()
			return nil, fmt.Errorf("storage: %s has no valid header", path)
		}
	}
	p.npages = p.meta.npages
	if p.meta.freelist != 0 {
		if err := p.loadFreelist(); err != nil {
			f.Close()
			return nil, err
		}
	}
	return p, nil
}

func (p *pager) close() error { return p.f.Close() }

func (p *pager) readRaw(id pgid) ([]byte, error) {
	if id < 2 {
		return nil, fmt.Errorf("storage: page %d out of range", id)
	}
	first := make([]byte, pageSize)
	if _, err := p.f.ReadAt(first, int64(id)*pageSize); err != nil {
		return nil, fmt.Errorf("storage: reading page %d: %w", id, err)
	}
	pages := int(binary.LittleEndian.Uint32(first[8:]))
	if pages <= 1 {
		return first, nil
	}
	if pages > 1<<20 {
		return nil, errBadPage
	}
	b := make([]byte, pages*pageSize)
	copy(b, first)
	if _, err := p.f.ReadAt(b[pageSize:], int64(id+1)*pageSize); err != nil {
		return nil, fmt.Errorf("storage: reading page %d: %w", id, err)
	}
	return b, nil
}

func (p *pager) read(id pgid) (*node, error) {
	p.mu.Lock()
	if el, ok := p.cache[id]; ok {
		p.lru.MoveToFront(el)
		n := el.Value.(*cached).n
		p.mu.Unlock()
		return n, nil
	}
	p.mu.Unlock()
	b, err := p.readRaw(id)
	if err != nil {
		return nil, err
	}
	n, err := decodeNode(b)
	if err != nil {
		return nil, fmt.Errorf("%w (page %d)", err, id)
	}
	p.remember(id, n, int64(len(b)))
	return n, nil
}

func (p *pager) remember(id pgid, n *node, size int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if el, ok := p.cache[id]; ok {
		c := el.Value.(*cached)
		p.cacheUse += size - c.size
		c.n, c.size = n, size
		p.lru.MoveToFront(el)
	} else {
		p.cache[id] = p.lru.PushFront(&cached{id: id, n: n, size: size})
		p.cacheUse += size
	}
	for p.cacheUse > p.cacheMax && p.lru.Len() > 1 {
		el := p.lru.Back()
		c := el.Value.(*cached)
		p.lru.Remove(el)
		delete(p.cache, c.id)
		p.cacheUse -= c.size
	}
}

func (p *pager) forget(id pgid) {
	p.mu.Lock()
	if el, ok := p.cache[id]; ok {
		p.cacheUse -= el.Value.(*cached).size
		p.lru.Remove(el)
		delete(p.cache, id)
	}
	p.mu.Unlock()
}

// alloc takes n pages in a row from the freelist, or grows the file
func (p *pager) alloc(n int) pgid {
	run := 0
	for i := range p.free {
		if i > 0 && p.free[i] == p.free[i-1]+1 {
			run++
		} else {
			run = 1
		}
		if run == n {
			start := p.free[i-n+1]
			p.free = append(p.free[:i-n+1], p.free[i+1:]...)
			return start
		}
	}
	id := pgid(p.npages)
	p.npages += uint64(n)
	return id
}

func (p *pager) write(id pgid, b []byte) error {
	if _, err := p.f.WriteAt(b, int64(id)*pageSize); err != nil {
		return fmt.Errorf("storage: writing page %d: %w", id, err)
	}
	return nil
}

// release makes pages freed at or before txid reusable
func (p *pager) release(upto uint64) {
	changed := false
	for tx, ids := range p.pending {
		if tx <= upto {
			p.free = append(p.free, ids...)
			delete(p.pending, tx)
			changed = true
		}
	}
	if changed {
		sort.Slice(p.free, func(i, j int) bool { return p.free[i] < p.free[j] })
	}
}

func (p *pager) loadFreelist() error {
	b, err := p.readRaw(p.meta.freelist)
	if err != nil {
		return err
	}
	used, err := checkPage(b)
	if err != nil || b[0] != kindFree {
		return fmt.Errorf("storage: freelist: %w", errBadPage)
	}
	cnt := int(binary.LittleEndian.Uint32(b[4:]))
	if hdrSize+cnt*8 > used {
		return errBadPage
	}
	p.free = make([]pgid, cnt)
	for i := range p.free {
		p.free[i] = pgid(binary.LittleEndian.Uint64(b[hdrSize+i*8:]))
	}
	sort.Slice(p.free, func(i, j int) bool { return p.free[i] < p.free[j] })
	return nil
}

// writeFreelist stores every free and pending page; after a restart no snapshot
// is open, so pending pages are free then
func (p *pager) writeFreelist() (pgid, error) {
	total := len(p.free)
	for _, ids := range p.pending {
		total += len(ids)
	}
	pages := (hdrSize + total*8 + pageSize - 1) / pageSize
	id := p.alloc(pages)
	all := make([]pgid, 0, total)
	all = append(all, p.free...)
	for _, ids := range p.pending {
		all = append(all, ids...)
	}
	b := make([]byte, hdrSize, hdrSize+len(all)*8)
	b[0] = kindFree
	binary.LittleEndian.PutUint32(b[4:], uint32(len(all)))
	for _, x := range all {
		b = binary.LittleEndian.AppendUint64(b, uint64(x))
	}
	sealed := seal(b)
	if len(sealed)/pageSize != pages {
		return 0, fmt.Errorf("storage: freelist size changed while writing")
	}
	return id, p.write(id, sealed)
}

func (p *pager) commitMeta(m meta) error {
	if err := p.f.Sync(); err != nil {
		return fmt.Errorf("storage: sync: %w", err)
	}
	if _, err := p.f.WriteAt(m.encode(), int64(m.txid%2)*pageSize); err != nil {
		return fmt.Errorf("storage: writing meta: %w", err)
	}
	if err := p.f.Sync(); err != nil {
		return fmt.Errorf("storage: sync: %w", err)
	}
	p.meta = m
	return nil
}
