package engine

import (
	"crypto/sha256"
	"encoding/json"
	"sync"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Only cache immutable compiled definitions from the deployment store.
// Instance variables, clocks, policies and authorization remain per transition.
const cacheSlots = 64

type programCache struct {
	mu    sync.Mutex
	slots [cacheSlots]struct {
		key     [32]byte
		program verify.Program
		valid   bool
	}
}

func (c *programCache) get(d Definition) (verify.Program, error) {
	if d.part != "" {
		part := d.part
		d.part = ""
		p, err := c.get(d)
		if err != nil {
			return p, err
		}
		return p.Part(part)
	}
	raw, err := json.Marshal(d)
	if err != nil || len(raw) > 128<<10 {
		return d.program()
	}
	key := sha256.Sum256(raw)
	slot := &c.slots[int(key[0])%cacheSlots]
	c.mu.Lock()
	if slot.valid && slot.key == key {
		p := slot.program
		c.mu.Unlock()
		return p, nil
	}
	c.mu.Unlock()
	p, err := d.program()
	if err == nil {
		c.mu.Lock()
		slot.key, slot.program, slot.valid = key, p, true
		c.mu.Unlock()
	}
	return p, err
}
