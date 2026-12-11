package judge

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sync"
)

// Cache keeps model answers between runs, so a rerun over unchanged
// paragraphs calls no model. Implementations must be safe for concurrent
// use: the judge asks from several goroutines.
type Cache interface {
	Get(key string) (float64, bool)
	Put(key string, v float64)
}

// CacheKey is the key of one model answer: a SHA-256 over the model id, the
// stage, the question text and the input. The model id is part of it, so a
// model upgrade (a new id) never reuses the old model's answers; the
// question text is part of it, so rewording a question asks again.
func CacheKey(modelID, stage, question, input string) string {
	h := sha256.New()
	for _, part := range []string{modelID, stage, question, input} {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(part)))
		h.Write(n[:]) // length-prefixed, so no two tuples hash the same bytes
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// MemCache is a Cache in memory that pay saves to a file between runs with
// Encode and loads with DecodeMemCache. The zero value is an empty cache
// ready to use.
type MemCache struct {
	mu sync.RWMutex
	m  map[string]float64
}

// NewMemCache returns an empty cache.
func NewMemCache() *MemCache { return &MemCache{m: map[string]float64{}} }

// Get returns the answer stored under key.
func (c *MemCache) Get(key string) (float64, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.m[key]
	return v, ok
}

// Put stores an answer. NaN and infinities are not stored: they are no
// answer, and JSON could not save them.
func (c *MemCache) Put(key string, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]float64{}
	}
	c.m[key] = v
}

// Len is the number of stored answers.
func (c *MemCache) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.m)
}

// cacheFormat is the version of the file Encode writes.
const cacheFormat = 1

type cacheFile struct {
	Format  int                `json:"format"`
	Entries map[string]float64 `json:"entries"`
}

// Encode writes the cache as JSON, keys sorted, so the same answers give
// the same file.
func (c *MemCache) Encode(w io.Writer) error {
	c.mu.RLock()
	f := cacheFile{Format: cacheFormat, Entries: make(map[string]float64, len(c.m))}
	for k, v := range c.m {
		f.Entries[k] = v
	}
	c.mu.RUnlock()
	return json.NewEncoder(w).Encode(f)
}

// DecodeMemCache reads a cache written by Encode.
func DecodeMemCache(r io.Reader) (*MemCache, error) {
	var f cacheFile
	if err := json.NewDecoder(r).Decode(&f); err != nil {
		return nil, fmt.Errorf("judge: decode cache: %w", err)
	}
	if f.Format != cacheFormat {
		return nil, fmt.Errorf("judge: cache format %d, this version reads %d", f.Format, cacheFormat)
	}
	c := NewMemCache()
	for k, v := range f.Entries {
		c.Put(k, v)
	}
	return c, nil
}
