package consul

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/Ak-Army/xlog"
	"github.com/hashicorp/consul/api"
	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config/backend"
	"github.com/Ak-Army/config/encoder"
	jsonenc "github.com/Ak-Army/config/encoder/json"
	"github.com/Ak-Army/config/encoder/toml"
	"github.com/Ak-Army/config/encoder/yaml"
)

type ConsulTestSuite struct {
	suite.Suite
	logs   *logSink
	agent  *fakeConsul
	client *api.Client
}

func TestConsul(t *testing.T) {
	suite.Run(t, new(ConsulTestSuite))
}

func (s *ConsulTestSuite) SetupTest() {
	s.logs = &logSink{}
	s.agent = newFakeConsul()
	client, err := api.NewClient(&api.Config{Address: s.agent.srv.URL})
	s.Require().NoError(err)
	s.client = client
}

func (s *ConsulTestSuite) TearDownTest() {
	s.agent.close()
}

// logSink collects log entries. The watch-plan goroutine may log while the test
// reads them, so it is locked; each test gets its own sink, so a late entry of
// an earlier test's goroutine cannot reach the next test.
type logSink struct {
	mu      sync.Mutex
	entries []map[string]any
}

func (l *logSink) write(fields map[string]any) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, fields)
	return nil
}

func (l *logSink) all() []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.entries)
}

func kvPair(key, value string, modifyIndex uint64) *api.KVPair {
	return &api.KVPair{Key: key, Value: []byte(value), ModifyIndex: modifyIndex}
}

// newLoggedConsul returns a consul backend whose log entries land in s.logs.
func (s *ConsulTestSuite) newLoggedConsul(opts ...Option) *consul {
	logger := xlog.New(xlog.Config{
		Level:          xlog.LevelDebug,
		DisablePooling: true,
		Output:         xlog.OutputFunc(s.logs.write),
	})
	ctx := xlog.NewContext(context.Background(), logger)
	return New(append(opts, WithOption(backend.WithContext(ctx)))...).(*consul)
}

// newServedConsul returns a logged consul backend reading the fake agent below
// the stripped "cfg/" prefix.
func (s *ConsulTestSuite) newServedConsul(opts ...Option) *consul {
	served := []Option{WithClient(s.client), WithPrefix("cfg/"), WithStripPrefix("cfg/")}
	return s.newLoggedConsul(append(served, opts...)...)
}

func (s *ConsulTestSuite) mustRead(c *consul, kvs ...*api.KVPair) *backend.Content {
	s.T().Helper()
	content, err := c.read(kvs)
	s.Require().NoError(err)
	return content
}

func (s *ConsulTestSuite) mustReadServed(c *consul) *backend.Content {
	s.T().Helper()
	content, err := c.Read()
	s.Require().NoError(err)
	return content
}

func (s *ConsulTestSuite) stringAt(data encoder.Data, enc encoder.Encoder, key string) string {
	s.T().Helper()
	s.Require().Contains(data, key)
	var value string
	s.Require().NoError(enc.Decode(data[key], &value))
	return value
}

func (s *ConsulTestSuite) tableAt(content *backend.Content, key string) encoder.Data {
	s.T().Helper()
	s.Require().Contains(content.Data, key)
	table, err := content.Encoder.DecodeData(content.Data[key])
	s.Require().NoError(err)
	return table
}

func (s *ConsulTestSuite) rawAt(data encoder.Data, key string) string {
	s.T().Helper()
	s.Require().Contains(data, key)
	raw, ok := data[key].(json.RawMessage)
	s.Require().True(ok, "leaf %q is %T, not json.RawMessage", key, data[key])
	return string(raw)
}

// singleWarning asserts that exactly one entry was logged, as a warning, and
// returns it.
func (s *ConsulTestSuite) singleWarning() map[string]any {
	s.T().Helper()
	logged := s.logs.all()
	s.Require().Len(logged, 1)
	s.Require().Equal("warn", logged[0][xlog.KeyLevel])
	return logged[0]
}

func (s *ConsulTestSuite) TestReadNilClient() {
	_, err := New().Read()
	s.ErrorContains(err, "client not set")
}

func (s *ConsulTestSuite) TestReadServesKeysBelowPrefix() {
	s.agent.set(kvPair("cfg/host", `"localhost"`, 1))
	content := s.mustReadServed(s.newServedConsul())
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
}

func (s *ConsulTestSuite) TestReadListError() {
	s.agent.set(kvPair("cfg/host", `"localhost"`, 1))
	s.agent.failWith(http.StatusInternalServerError)
	_, err := s.newServedConsul().Read()
	s.ErrorContains(err, "500")
}

// TestReadFailsAfterAllKeysDeleted pins the startup side of a deleted prefix:
// Consul answers 404, which Read reports, while a running watcher delivers an
// empty update instead (TestWatchDeliversEmptyContentAfterAllKeysDeleted).
func (s *ConsulTestSuite) TestReadFailsAfterAllKeysDeleted() {
	c := s.newServedConsul()
	s.agent.set(kvPair("cfg/host", `"localhost"`, 1))
	s.mustReadServed(c)
	s.agent.set()
	_, err := c.Read()
	s.EqualError(err, "source not found: cfg/")
}

// TestReadHonoursCancelledContext: the List request is bound to the backend's
// context, so an agent that never answers cannot block Read once the context
// is done. The agent here would answer: without the binding Read succeeds.
func (s *ConsulTestSuite) TestReadHonoursCancelledContext() {
	s.agent.set(kvPair("cfg/host", `"localhost"`, 1))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(WithClient(s.client), WithPrefix("cfg/"), WithOption(backend.WithContext(ctx))).Read()
	s.ErrorIs(err, context.Canceled)
}

func (s *ConsulTestSuite) TestReadWithoutContext() {
	s.agent.set(kvPair("cfg/host", `"localhost"`, 1))
	c := s.newServedConsul()
	c.opts.Context = nil
	content := s.mustReadServed(c)
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
}

func (s *ConsulTestSuite) TestReadDropsOnlyTheNaNKey() {
	s.agent.set(kvPair("cfg/a", `1`, 1), kvPair("cfg/b", `.nan`, 2))
	content := s.mustReadServed(s.newServedConsul(WithOption(backend.WithEncoder(yaml.New()))))
	s.JSONEq(`1`, s.rawAt(content.Data, "a"))
	s.NotContains(content.Data, "b")
	s.Equal("cfg/b", s.singleWarning()["key"])
}

func (s *ConsulTestSuite) TestReadPicksUpFixedNaNKey() {
	c := s.newServedConsul(WithOption(backend.WithEncoder(yaml.New())))
	s.agent.set(kvPair("cfg/a", `1`, 1), kvPair("cfg/b", `.nan`, 2))
	s.mustReadServed(c)
	s.agent.set(kvPair("cfg/a", `1`, 1), kvPair("cfg/b", `2.5`, 3))
	content := s.mustReadServed(c)
	s.JSONEq(`2.5`, s.rawAt(content.Data, "b"))
}

// TestReadDropsYAMLKeysWithTheSameString: a value whose mapping keys 1 and 1.0
// both become "1" is unusable like any undecodable value; the other keys load.
func (s *ConsulTestSuite) TestReadDropsYAMLKeysWithTheSameString() {
	s.agent.set(kvPair("cfg/a", `1`, 1), kvPair("cfg/m", `{1: a, 1.0: b}`, 2))
	content := s.mustReadServed(s.newServedConsul(WithOption(backend.WithEncoder(yaml.New()))))
	s.JSONEq(`1`, s.rawAt(content.Data, "a"))
	s.NotContains(content.Data, "m")
	s.Equal("cfg/m", s.singleWarning()["key"])
}

func (s *ConsulTestSuite) TestReadStringifiesYAMLNonStringKeys() {
	s.agent.set(kvPair("cfg/m", `{1: a}`, 1))
	content := s.mustReadServed(s.newServedConsul(WithOption(backend.WithEncoder(yaml.New()))))
	s.JSONEq(`{"1":"a"}`, s.rawAt(content.Data, "m"))
}

func (s *ConsulTestSuite) TestReadDropsTOMLNaNKey() {
	s.agent.set(kvPair("cfg/ok", `x = 1`, 1), kvPair("cfg/t", `x = nan`, 1))
	content := s.mustReadServed(s.newServedConsul(WithOption(backend.WithEncoder(toml.New()))))
	s.Contains(content.Data, "ok")
	s.NotContains(content.Data, "t")
	s.Equal("cfg/t", s.singleWarning()["key"])
}

func (s *ConsulTestSuite) TestReadKV() {
	c := New().(*consul)
	content, err := c.read(api.KVPairs{
		{Key: "host", Value: []byte(`"localhost"`)},
		{Key: "db/name", Value: []byte(`"cfg"`)},
	})
	s.Require().NoError(err)
	// Values must survive verbatim: a []byte stored into the map would be
	// base64-encoded by the JSON encoder.
	var host string
	s.Require().NoError(content.Encoder.Decode(content.Data["host"], &host))
	s.Require().Equal("localhost", host)
	dbData, err := content.Encoder.DecodeData(content.Data["db"])
	s.Require().NoError(err)
	var dbName string
	s.Require().NoError(content.Encoder.Decode(dbData["name"], &dbName))
	s.Require().Equal("cfg", dbName)
}

// assertTableDocument: each consul value is a document in the configured
// encoder's own format (not JSON), so a nested-struct value is fed in the
// native table syntax of the encoder and must resolve to db.name = "cfg".
func (s *ConsulTestSuite) assertTableDocument(enc encoder.Encoder, document string) {
	s.T().Helper()
	content := s.mustRead(New(WithOption(backend.WithEncoder(enc))).(*consul), kvPair("db", document, 1))
	s.Equal("cfg", s.stringAt(s.tableAt(content, "db"), content.Encoder, "name"))
}

func (s *ConsulTestSuite) TestReadKVJSONTableDocument() {
	s.assertTableDocument(jsonenc.New(), `{"name":"cfg"}`)
}

func (s *ConsulTestSuite) TestReadKVYAMLTableDocument() {
	s.assertTableDocument(yaml.New(), "name: cfg")
}

func (s *ConsulTestSuite) TestReadKVTOMLTableDocument() {
	s.assertTableDocument(toml.New(), `name = "cfg"`)
}

// TestReadKVValueDocumentMerge covers the "any node + merge" model: a value that
// is a whole table document composes with a deeper path key targeting inside it.
func (s *ConsulTestSuite) TestReadKVValueDocumentMerge() {
	c := New(WithOption(backend.WithEncoder(toml.New()))).(*consul)
	content, err := c.read(api.KVPairs{
		// A table document stored at db, plus a scalar leaf nested via the path.
		{Key: "db", Value: []byte("host = \"h\"\nport = 5432")},
		{Key: "db/pass", Value: []byte(`pass = "secret"`)},
	})
	s.Require().NoError(err)
	dbData, err := content.Encoder.DecodeData(content.Data["db"])
	s.Require().NoError(err)
	var host string
	s.Require().NoError(content.Encoder.Decode(dbData["host"], &host))
	s.Require().Equal("h", host)
	var port int
	s.Require().NoError(content.Encoder.Decode(dbData["port"], &port))
	s.Require().Equal(5432, port)
	passData, err := content.Encoder.DecodeData(dbData["pass"])
	s.Require().NoError(err)
	var pass string
	s.Require().NoError(content.Encoder.Decode(passData["pass"], &pass))
	s.Require().Equal("secret", pass)
}

// TestReadKVTomlScalarSkipped documents the TOML limitation: TOML has no
// bare-scalar document, so a scalar value under the TOML encoder is an unusable
// key that is skipped rather than a silently mis-parsed value.
func (s *ConsulTestSuite) TestReadKVTomlScalarSkipped() {
	c := s.newLoggedConsul(WithOption(backend.WithEncoder(toml.New())))
	content := s.mustRead(c, kvPair("host", `localhost`, 1))
	s.NotContains(content.Data, "host")
}

func (s *ConsulTestSuite) TestReadKVStripsPrefix() {
	c := s.newLoggedConsul(WithStripPrefix("vcc/"))
	content := s.mustRead(c, kvPair("vcc/", ``, 1), kvPair("vcc/host", `"localhost"`, 1))
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
}

// TestReadKVMergesValueTableWithPathTable: a table nested in a value composes
// with a table stored at the deeper path pointing at the same node.
func (s *ConsulTestSuite) TestReadKVMergesValueTableWithPathTable() {
	content := s.mustRead(s.newLoggedConsul(),
		kvPair("db", `{"auth":{"user":"u"}}`, 1),
		kvPair("db/auth", `{"pass":"p"}`, 1),
	)
	auth := s.tableAt(&backend.Content{Data: s.tableAt(content, "db"), Encoder: content.Encoder}, "auth")
	s.Equal("u", s.stringAt(auth, content.Encoder, "user"))
	s.Equal("p", s.stringAt(auth, content.Encoder, "pass"))
}

// TestReadKVMergesNestedTables: tables present on both sides of a merge are
// merged recursively, not replaced.
func (s *ConsulTestSuite) TestReadKVMergesNestedTables() {
	content := s.mustRead(s.newLoggedConsul(),
		kvPair("a", `{"b":{"c":{"y":2}}}`, 1),
		kvPair("a/b", `{"c":{"x":1}}`, 1),
	)
	s.JSONEq(`{"b":{"c":{"x":1,"y":2}}}`, s.rawAt(content.Data, "a"))
}

// TestReadKVPathTableWinsScalarCollision: a scalar set both in a value table and
// in a deeper path key's table takes the deeper key's value.
func (s *ConsulTestSuite) TestReadKVPathTableWinsScalarCollision() {
	content := s.mustRead(s.newLoggedConsul(),
		kvPair("a", `{"b":{"c":1}}`, 1),
		kvPair("a/b", `{"c":2}`, 1),
	)
	s.JSONEq(`{"b":{"c":2}}`, s.rawAt(content.Data, "a"))
	s.Empty(s.logs.all())
}

func (s *ConsulTestSuite) TestWatcherDisabledByDefault() {
	w, err := New(WithPrefix("cfg/")).Watcher()
	s.NoError(err)
	s.Nil(w)
}

func (s *ConsulTestSuite) TestWatcherEnabledByOption() {
	w, err := New(WithPrefix("cfg/"), WithOption(backend.WithWatcher())).Watcher()
	s.NoError(err)
	s.NotNil(w)
}

func (s *ConsulTestSuite) TestReadKVSkipsUndecodableKey() {
	content := s.mustRead(s.newLoggedConsul(),
		kvPair("cica", `miau`, 1),
		kvPair("host", `"localhost"`, 1),
	)
	s.NotContains(content.Data, "cica")
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
}

func (s *ConsulTestSuite) TestReadKVKeepsLastValidValue() {
	c := s.newLoggedConsul()
	s.mustRead(c, kvPair("host", `"localhost"`, 1))
	content := s.mustRead(c, kvPair("host", `"broken`, 2))
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
}

func (s *ConsulTestSuite) TestReadKVKeepsLastValidValueWhileKeyStaysBroken() {
	c := s.newLoggedConsul()
	s.mustRead(c, kvPair("host", `"localhost"`, 1))
	s.mustRead(c, kvPair("host", `"broken`, 2))
	content := s.mustRead(c, kvPair("host", `"broken`, 2), kvPair("other", `1`, 3))
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
}

func (s *ConsulTestSuite) TestReadKVForgetsLastValidValueOfDeletedKey() {
	c := s.newLoggedConsul()
	s.mustRead(c, kvPair("host", `"localhost"`, 1))
	s.mustRead(c, kvPair("other", `1`, 2))
	content := s.mustRead(c, kvPair("host", `"broken`, 3))
	s.NotContains(content.Data, "host")
}

// TestReadKVLastValidTableDropsMergedPaths: a deeper path key merges into the
// table of its parent key, which must not leak into the parent's last valid value.
func (s *ConsulTestSuite) TestReadKVLastValidTableDropsMergedPaths() {
	c := s.newLoggedConsul()
	s.mustRead(c, kvPair("db", `{"name":"cfg"}`, 1), kvPair("db/pass", `"secret"`, 1))
	db := s.tableAt(s.mustRead(c, kvPair("db", `{broken`, 2)), "db")
	s.Contains(db, "name")
	s.NotContains(db, "pass")
}

// TestReadKVEmptyValueClearsKey: an ON→OFF switch written as a non-empty value
// followed by an empty one must end up absent, not revived from the ON value.
func (s *ConsulTestSuite) TestReadKVEmptyValueClearsKey() {
	c := s.newLoggedConsul()
	s.mustRead(c, kvPair("drain/c/s/e", `["drain"]`, 1), kvPair("host", `"localhost"`, 1))
	content := s.mustRead(c, kvPair("drain/c/s/e", ``, 2), kvPair("host", `"localhost"`, 1))
	s.NotContains(content.Data, "drain")
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
	s.Empty(s.logs.all())

	content = s.mustRead(c, kvPair("drain/c/s/e", `{broken`, 3))
	s.NotContains(content.Data, "drain")
}

func (s *ConsulTestSuite) TestReadKVSkipsEmptyValueSilently() {
	c := s.newLoggedConsul()
	content := s.mustRead(c, kvPair("init", ``, 1), kvPair("host", `"localhost"`, 1))
	s.NotContains(content.Data, "init")
	s.Equal("localhost", s.stringAt(content.Data, content.Encoder, "host"))
	s.Empty(s.logs.all())
}

func (s *ConsulTestSuite) TestReadKVSkipsFolderKeySilently() {
	c := s.newLoggedConsul()
	content := s.mustRead(c, kvPair("db/", ``, 1), kvPair("db/name", `"cfg"`, 1))
	s.Equal("cfg", s.stringAt(s.tableAt(content, "db"), content.Encoder, "name"))
	s.Empty(s.logs.all())
}

func (s *ConsulTestSuite) TestReadKVReportsUnusableKey() {
	s.mustRead(s.newLoggedConsul(), kvPair("cica", `miau`, 7))
	warning := s.singleWarning()
	s.Equal("Unable to use Consul value", warning[xlog.KeyMessage])
	s.Equal("cica", warning["key"])
	s.Equal(uint64(7), warning["modifyIndex"])
	s.Equal(false, warning["lastValidKept"])
	s.Contains(warning, xlog.KeyError)
}

func (s *ConsulTestSuite) TestReadKVReportsLastValidKept() {
	c := s.newLoggedConsul()
	s.mustRead(c, kvPair("host", `"localhost"`, 1))
	s.mustRead(c, kvPair("host", `"broken`, 2))
	s.Equal(true, s.singleWarning()["lastValidKept"])
}

func (s *ConsulTestSuite) TestReadKVReportsUnusableKeyOncePerVersion() {
	c := s.newLoggedConsul()
	s.mustRead(c, kvPair("cica", `miau`, 7))
	s.mustRead(c, kvPair("cica", `miau`, 7), kvPair("other", `1`, 8))
	s.Len(s.logs.all(), 1)
}

func (s *ConsulTestSuite) TestReadKVReportsNewVersionOfUnusableKey() {
	c := s.newLoggedConsul()
	s.mustRead(c, kvPair("cica", `miau`, 7))
	s.mustRead(c, kvPair("cica", `vau`, 8))
	s.Len(s.logs.all(), 2)
}

// TestReadKVDeepNesting covers the subtree-marshal path (nested maps below the
// top level must keep their RawMessage leaves verbatim).
func (s *ConsulTestSuite) TestReadKVDeepNesting() {
	c := New().(*consul)
	content, err := c.read(api.KVPairs{
		{Key: "a/b/c/value", Value: []byte(`42`)},
		{Key: "a/b/other", Value: []byte(`"x"`)},
	})
	s.Require().NoError(err)
	bData, err := content.Encoder.DecodeData(content.Data["a"])
	s.Require().NoError(err)
	cData, err := content.Encoder.DecodeData(bData["b"])
	s.Require().NoError(err)
	var other string
	s.Require().NoError(content.Encoder.Decode(cData["other"], &other))
	s.Require().Equal("x", other)
	leafData, err := content.Encoder.DecodeData(cData["c"])
	s.Require().NoError(err)
	var value int
	s.Require().NoError(content.Encoder.Decode(leafData["value"], &value))
	s.Require().Equal(42, value)
}

// TestReadPathConflictSkipsLaterKey verifies a key that is both a leaf and a
// prefix drops the later key (consul lists keys in lexicographic order)
// instead of panicking on the type assertion.
func (s *ConsulTestSuite) TestReadPathConflictSkipsLaterKey() {
	content := s.mustRead(s.newLoggedConsul(), kvPair("a", `"leaf"`, 1), kvPair("a/b", `"child"`, 1))
	s.Equal("leaf", s.stringAt(content.Data, content.Encoder, "a"))
	s.Equal("a/b", s.singleWarning()["key"])
}
