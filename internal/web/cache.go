package web

import (
	"container/list"
	"sync"

	"hotelmail/internal/mailparse"
)

// msgCache hält kürzlich geöffnete Nachrichten im Speicher (begrenzte Größe),
// damit Anzeige, Inhalt und Anhänge nicht jeweils neu vom Server geladen werden.
type msgCache struct {
	mu    sync.Mutex
	max   int
	size  int
	ll    *list.List
	items map[int64]*list.Element
}

type cacheEntry struct {
	id   int64
	p    *mailparse.Parsed
	size int
}

func newMsgCache(maxBytes int) *msgCache {
	return &msgCache{max: maxBytes, ll: list.New(), items: map[int64]*list.Element{}}
}

func (c *msgCache) get(id int64) *mailparse.Parsed {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[id]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*cacheEntry).p
	}
	return nil
}

func (c *msgCache) put(id int64, p *mailparse.Parsed, size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if size > c.max/4 {
		return
	}
	if e, ok := c.items[id]; ok {
		c.remove(e)
	}
	c.items[id] = c.ll.PushFront(&cacheEntry{id: id, p: p, size: size})
	c.size += size
	for c.size > c.max {
		c.remove(c.ll.Back())
	}
}

func (c *msgCache) drop(id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[id]; ok {
		c.remove(e)
	}
}

func (c *msgCache) remove(e *list.Element) {
	ce := e.Value.(*cacheEntry)
	c.ll.Remove(e)
	delete(c.items, ce.id)
	c.size -= ce.size
}

func (c *msgCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = map[int64]*list.Element{}
	c.size = 0
}
