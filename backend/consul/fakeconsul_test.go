package consul

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/hashicorp/consul/api"
)

// fakeConsul emulates the Consul KV list endpoint the consul api v1.35.0 uses
// for KV().List: GET /v1/kv/<prefix>?recurse answers a JSON array of KV pairs
// (Value base64) with an X-Consul-Index header, or 404 when no key matches.
// A request carrying the current index is a blocking query: it waits for the
// next set, as the watch plan expects.
type fakeConsul struct {
	srv *httptest.Server

	mu      sync.Mutex
	kvs     api.KVPairs
	index   uint64
	status  int           // non-zero: every request fails with this status
	changed chan struct{} // closed and replaced by every set
	closing chan struct{} // closed at test end to release blocked requests
}

func newFakeConsul() *fakeConsul {
	f := &fakeConsul{
		index:   1,
		changed: make(chan struct{}),
		closing: make(chan struct{}),
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// set replaces the whole KV store, as a Consul write or delete would.
func (f *fakeConsul) set(kvs ...*api.KVPair) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kvs = kvs
	f.index++
	close(f.changed)
	f.changed = make(chan struct{})
}

func (f *fakeConsul) failWith(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}

func (f *fakeConsul) close() {
	close(f.closing)
	f.srv.Close()
}

func (f *fakeConsul) serve(w http.ResponseWriter, r *http.Request) {
	if !f.waitForChange(r) {
		return
	}
	kvs, index, status := f.list(strings.TrimPrefix(r.URL.Path, "/v1/kv/"))
	w.Header().Set("X-Consul-Index", strconv.FormatUint(index, 10))
	w.Header().Set("X-Consul-LastContact", "0")
	switch {
	case status != 0:
		w.WriteHeader(status)
	case len(kvs) == 0:
		w.WriteHeader(http.StatusNotFound)
	default:
		_ = json.NewEncoder(w).Encode(kvs)
	}
}

// waitForChange holds a blocking query (one carrying the current index) until
// the next set. It returns false when the client gave up or the test ended.
func (f *fakeConsul) waitForChange(r *http.Request) bool {
	f.mu.Lock()
	current := strconv.FormatUint(f.index, 10)
	changed := f.changed
	f.mu.Unlock()
	if r.URL.Query().Get("index") != current {
		return true
	}
	select {
	case <-changed:
		return true
	case <-r.Context().Done():
		return false
	case <-f.closing:
		return false
	}
}

func (f *fakeConsul) list(prefix string) (kvs api.KVPairs, index uint64, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	matching := slices.DeleteFunc(slices.Clone(f.kvs), func(kv *api.KVPair) bool {
		return !strings.HasPrefix(kv.Key, prefix)
	})
	return matching, f.index, f.status
}
