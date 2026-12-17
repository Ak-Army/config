package consul

import (
	"math"

	"github.com/Ak-Army/xlog"
	"github.com/hashicorp/consul/api"

	"github.com/Ak-Army/config/backend"
	"github.com/Ak-Army/config/encoder"
)

// nanEncoder breaks the DecodeValue contract on purpose: its value does not
// marshal to JSON, so the read of an update fails.
type nanEncoder struct {
	encoder.Encoder
}

func (nanEncoder) DecodeValue(any) (any, error) {
	return math.NaN(), nil
}

// newServedWatcher returns the watcher of a logged consul backend reading the
// fake agent below the stripped "cfg/" prefix.
func (s *ConsulTestSuite) newServedWatcher(opts ...Option) *watcher {
	s.T().Helper()
	w, err := newWatcher(s.newServedConsul(opts...))
	s.Require().NoError(err)
	return w.(*watcher)
}

// assertNothingDelivered is called after the handler returned synchronously:
// an unbuffered send it made would still be pending here.
func (s *ConsulTestSuite) assertNothingDelivered(w *watcher) {
	s.T().Helper()
	select {
	case content := <-w.ch:
		s.Failf("nothing must be delivered", "got %+v", content)
	default:
	}
}

func (s *ConsulTestSuite) TestWatchDeliversFirstContent() {
	s.agent.set(kvPair("cfg/host", `"localhost"`, 1))
	w := s.newServedWatcher()
	defer w.Stop()
	content := <-w.Watch()
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
}

// TestWatchDeliversEmptyContentAfterAllKeysDeleted pins the running side of a
// deleted prefix: the watcher delivers an update with no keys, while Read
// fails (TestReadFailsAfterAllKeysDeleted).
func (s *ConsulTestSuite) TestWatchDeliversEmptyContentAfterAllKeysDeleted() {
	s.agent.set(kvPair("cfg/host", `"localhost"`, 1))
	w := s.newServedWatcher()
	defer w.Stop()
	updates := w.Watch()
	<-updates
	s.agent.set()
	content := <-updates
	s.Empty(content.Data)
}

// TestStopEndsDelivery: after Stop a late update is abandoned, so the handler
// returns instead of blocking the watch-plan goroutine forever.
func (s *ConsulTestSuite) TestStopEndsDelivery() {
	s.agent.set(kvPair("cfg/host", `"localhost"`, 1))
	w := s.newServedWatcher()
	<-w.Watch()
	w.Stop()
	w.handle(2, api.KVPairs{kvPair("cfg/host", `"other"`, 2)})
	s.assertNothingDelivered(w)
}

// TestHandleDropsWrongType: the watch handler must not deliver anything (and
// must not panic) on data that is not a KV list; the drop is logged so a stale
// config is diagnosable.
func (s *ConsulTestSuite) TestHandleDropsWrongType() {
	w := s.newServedWatcher()
	w.handle(1, "not a KVPairs")
	s.assertNothingDelivered(w)
	warning := s.singleWarning()
	s.Equal("Unable to use Consul watch update, update dropped", warning[xlog.KeyMessage])
	s.Equal("cfg/", warning["prefix"])
	err, ok := warning[xlog.KeyError].(error)
	s.Require().True(ok)
	s.EqualError(err, "unexpected data type string")
}

func (s *ConsulTestSuite) TestHandleDropsUnreadableUpdate() {
	w := s.newServedWatcher(WithOption(backend.WithEncoder(nanEncoder{})))
	w.handle(1, api.KVPairs{kvPair("cfg/x", `1`, 1)})
	s.assertNothingDelivered(w)
	logged := s.logs.all()
	s.Require().Len(logged, 1)
	s.Equal("error", logged[0][xlog.KeyLevel])
	s.Equal("Unable to read Consul watch update, update dropped", logged[0][xlog.KeyMessage])
	s.Equal("cfg/", logged[0]["prefix"])
	s.Contains(logged[0], xlog.KeyError)
}

// TestHandleDeliversDespiteUnusableKey: an update with one unusable key is still
// delivered, so the other keys do not stay stale.
func (s *ConsulTestSuite) TestHandleDeliversDespiteUnusableKey() {
	w := s.newServedWatcher()
	go w.handle(1, api.KVPairs{kvPair("cfg/a", `"leaf"`, 1), kvPair("cfg/a/b", `"child"`, 1)})
	content := <-w.ch
	s.Equal("leaf", s.stringAt(content.Data, content.Encoder, "a"))
}
