package app

// sourceLRU is a bounded O(1) least-recently-used cache: a map to an index
// in an intrusive doubly-linked list stored in a slice. Hits move the
// entry to the front without allocating; puts reuse evicted slots and call
// onEvict outside the cache's bookkeeping.
//
// Not goroutine-safe: callers that share one across goroutines hold their
// own mutex.
type sourceLRU[K comparable, V any] struct {
	capacity int
	m        map[K]int
	ent      []sourceLRUEnt[K, V]
	free     []int
	head     int // most recently used, -1 when empty
	tail     int // least recently used
	onEvict  func(K, V)
}

type sourceLRUEnt[K comparable, V any] struct {
	key        K
	val        V
	prev, next int
	live       bool
}

func newSourceLRU[K comparable, V any](capacity int, onEvict func(K, V)) *sourceLRU[K, V] {
	return &sourceLRU[K, V]{
		capacity: capacity,
		m:        make(map[K]int, capacity),
		head:     -1,
		tail:     -1,
		onEvict:  onEvict,
	}
}

// get returns k's value, marking it most recently used.
func (c *sourceLRU[K, V]) get(k K) (V, bool) {
	var zero V
	if c == nil || c.capacity <= 0 {
		return zero, false
	}
	i, ok := c.m[k]
	if !ok {
		return zero, false
	}
	c.moveFront(i)
	return c.ent[i].val, true
}

// put stores v under k, evicting the least recently used entry when full.
func (c *sourceLRU[K, V]) put(k K, v V) {
	if c == nil || c.capacity <= 0 {
		return
	}
	if i, ok := c.m[k]; ok {
		c.ent[i].val = v
		c.moveFront(i)
		return
	}
	i := 0
	if n := len(c.free); n > 0 {
		i = c.free[n-1]
		c.free = c.free[:n-1]
	} else {
		i = len(c.ent)
		c.ent = append(c.ent, sourceLRUEnt[K, V]{})
	}
	e := &c.ent[i]
	e.key, e.val, e.live = k, v, true
	e.prev, e.next = -1, c.head
	if c.head >= 0 {
		c.ent[c.head].prev = i
	}
	c.head = i
	if c.tail < 0 {
		c.tail = i
	}
	c.m[k] = i
	if len(c.m) > c.capacity {
		c.evictTail()
	}
}

// clear drops every entry, calling onEvict for each.
func (c *sourceLRU[K, V]) clear() {
	if c == nil {
		return
	}
	for c.tail >= 0 {
		c.evictTail()
	}
}

func (c *sourceLRU[K, V]) evictTail() {
	i := c.tail
	if i < 0 {
		return
	}
	e := &c.ent[i]
	k, v := e.key, e.val
	c.tail = e.prev
	if c.tail >= 0 {
		c.ent[c.tail].next = -1
	} else {
		c.head = -1
	}
	delete(c.m, k)
	c.release(i)
	if c.onEvict != nil {
		c.onEvict(k, v)
	}
}

func (c *sourceLRU[K, V]) release(i int) {
	e := &c.ent[i]
	var zk K
	var zv V
	e.key, e.val, e.prev, e.next, e.live = zk, zv, -1, -1, false
	c.free = append(c.free, i)
}

func (c *sourceLRU[K, V]) moveFront(i int) {
	if i == c.head {
		return
	}
	e := &c.ent[i]
	if e.prev >= 0 {
		c.ent[e.prev].next = e.next
	}
	if e.next >= 0 {
		c.ent[e.next].prev = e.prev
	} else {
		c.tail = e.prev
	}
	e.prev = -1
	e.next = c.head
	if c.head >= 0 {
		c.ent[c.head].prev = i
	}
	c.head = i
	if c.tail < 0 {
		c.tail = i
	}
}

func (c *sourceLRU[K, V]) len() int {
	if c == nil {
		return 0
	}
	return len(c.m)
}
