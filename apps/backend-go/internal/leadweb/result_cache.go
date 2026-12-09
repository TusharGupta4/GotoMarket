package leadweb

// ResultCache is the search-result cache used by Searcher. Process-local *Cache
// and RedisResultCache both implement it so workers can share hits.
type ResultCache interface {
	Get(key string) ([]Hit, bool)
	Put(key string, hits []Hit, empty bool)
}
