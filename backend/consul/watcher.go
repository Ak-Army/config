package consul

import (
	"fmt"
	"sync"

	"github.com/Ak-Army/xlog"
	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/api/watch"
	"github.com/hashicorp/go-hclog"

	"github.com/Ak-Army/config/backend"
)

type watcher struct {
	c *consul

	wp       *watch.Plan
	ch       chan *backend.Content
	exit     chan bool
	logger   xlog.Logger
	stopOnce sync.Once
}

func newWatcher(c *consul) (backend.Watcher, error) {
	w := &watcher{
		c:      c,
		ch:     make(chan *backend.Content),
		exit:   make(chan bool),
		logger: xlog.FromContext(c.opts.Context),
	}
	wp, err := watch.Parse(map[string]any{"type": "keyprefix", "prefix": c.prefix})
	if err != nil {
		return nil, err
	}
	wp.Handler = w.handle
	w.wp = wp
	return w, nil
}

func (w *watcher) handle(idx uint64, data any) {
	if data == nil {
		return
	}
	kvs, ok := data.(api.KVPairs)
	if !ok {
		// A swallowed update means the app silently keeps stale config until
		// the next KV change, so leave a trace.
		w.logger.Warn("Unable to use Consul watch update, update dropped", w.logFields(),
			fmt.Errorf("unexpected data type %T", data))
		return
	}
	cs, err := w.c.read(kvs)
	if err != nil {
		w.logger.Error("Unable to read Consul watch update, update dropped", w.logFields(), err)
		return
	}
	// The consumer may have stopped reading (context canceled); a bare send
	// would block this handler and leak the watch-plan goroutine forever.
	select {
	case w.ch <- cs:
	case <-w.exit:
	}
}

func (w *watcher) Watch() <-chan *backend.Content {
	go func() {
		err := w.wp.RunWithClientAndHclog(w.c.client, hclog.New(&hclog.LoggerOptions{Name: "watch:", Output: w.logger}))
		if err != nil {
			w.logger.Error("Unable to watch Consul prefix", w.logFields(), err)
		}
	}()
	return w.ch
}

// logFields builds the fields per call: SetField on the context logger would
// write into the application's shared logger, racing its other users.
func (w *watcher) logFields() xlog.F {
	return xlog.F{"prefix": w.c.prefix}
}

func (w *watcher) Stop() {
	w.stopOnce.Do(func() {
		w.wp.Stop()
		close(w.exit)
	})
}
