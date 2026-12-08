package server

// CacheStore is the small key/value store behind /cache.
//
// Android uses SharedPreferences because a source's cacheResolve() writes
// through the local server. The desktop app keeps the same shape but lets the
// caller choose the backing store, so the endpoint works with both the JSON
// files used before P3 and the SQLite store used after.
type CacheStore interface {
	Get(key string) (string, bool)
	Put(key, value string) error
	Delete(key string) error
}

// MemoryCache is a CacheStore for tests and for a cache-less run.
type MemoryCache struct {
	values map[string]string
}

// NewMemoryCache builds an empty store.
func NewMemoryCache() *MemoryCache { return &MemoryCache{values: map[string]string{}} }

// Get reads a value.
func (c *MemoryCache) Get(key string) (string, bool) {
	value, ok := c.values[key]
	return value, ok
}

// Put writes a value.
func (c *MemoryCache) Put(key, value string) error {
	c.values[key] = value
	return nil
}

// Delete removes a value.
func (c *MemoryCache) Delete(key string) error {
	delete(c.values, key)
	return nil
}
