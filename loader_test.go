package config

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config/backend"
	"github.com/Ak-Army/config/backend/env"
	"github.com/Ak-Army/config/backend/file"
	"github.com/Ak-Army/config/backend/memory"
	"github.com/Ak-Army/config/crypto"
	"github.com/Ak-Army/config/crypto/aesgcm"
	"github.com/Ak-Army/config/encoder"
	"github.com/Ak-Army/config/encoder/toml"
	"github.com/Ak-Army/config/encoder/yaml"
)

type ConfigTestSuite struct {
	suite.Suite
	files  []*os.File
	cancel context.CancelFunc
	ctx    context.Context
}

func TestConfig(t *testing.T) {
	suite.Run(t, new(ConfigTestSuite))
}

func (s *ConfigTestSuite) SetupTest() {
	s.ctx, s.cancel = context.WithCancel(context.Background())
}

func (s *ConfigTestSuite) TearDownTest() {
	s.cancel()
	for _, f := range s.files {
		s.Nil(f.Close())
		s.Nil(os.Remove(f.Name()))
	}
	s.files = []*os.File{}
}

// snapshotHandler seeds a Store with a caller-supplied default for the tests.
// A nil def yields a zero-valued *T for every load.
type snapshotHandler[T any] struct {
	def func() *T
}

func (h snapshotHandler[T]) Default() *T {
	if h.def != nil {
		return h.def()
	}
	return new(T)
}

func (snapshotHandler[T]) Set(*T) {}

func (s *ConfigTestSuite) TestLoad() {
	type nested struct {
		Int    int    `config:"int"`
		String string `config:"string"`
	}

	type testStruct struct {
		Bool            bool    `config:"bool"`
		Int             int     `config:"int"`
		Int8            int8    `config:"int8"`
		Int16           int16   `config:"int16"`
		Int32           int32   `config:"int32"`
		Int64           int64   `config:"int64"`
		Uint            uint    `config:"uint"`
		Uint8           uint8   `config:"uint8"`
		Uint16          uint16  `config:"uint16"`
		Uint32          uint32  `config:"uint32"`
		Uint64          uint64  `config:"uint64"`
		Float32         float32 `config:"float32"`
		Float64         float64 `config:"float64"`
		Ptr             *string `config:"ptr"`
		String          string  `config:"string"`
		Struct          nested
		StructPtrNil    *nested
		StructPtrNotNil *nested
		Ignored         string
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"bool":true}`)).Name(),
		)),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{`+
				fmt.Sprintf(`"int":%d,`, math.MaxInt64)+
				fmt.Sprintf(`"int8":%d,`, math.MaxInt8)+
				fmt.Sprintf(`"int16":%d,`, math.MaxInt16)+
				fmt.Sprintf(`"int32":%d,`, math.MaxInt32)+
				fmt.Sprintf(`"int64":%d`, math.MaxInt64)+
				`}`)).Name(),
		)),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{`+
				fmt.Sprintf(`"uint":%d,`, math.MaxUint32)+
				fmt.Sprintf(`"uint8":%d,`, math.MaxUint8)+
				fmt.Sprintf(`"uint16":%d,`, math.MaxUint16)+
				fmt.Sprintf(`"uint32":%d,`, math.MaxUint32)+
				fmt.Sprintf(`"uint64":%d`, math.MaxUint32)+
				`}`)).Name(),
		)),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{`+
				fmt.Sprintf(`"float32":%f,`, math.MaxFloat32)+
				fmt.Sprintf(`"float64":%f`, math.MaxFloat64)+
				`}`)).Name(),
		)),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{`+
				`"ptr": "ptr",`+
				`"string": "string"`+
				`}`)).Name(),
		)),
	)
	s.Nil(err)
	ptr := "ptr"
	store := NewStore[testStruct](snapshotHandler[testStruct]{def: func() *testStruct {
		return &testStruct{StructPtrNotNil: new(nested)}
	}})
	err = Load(loader, store)
	s.Nil(err, "Load got err")
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal(testStruct{
		Bool:    true,
		Int:     math.MaxInt64,
		Int8:    math.MaxInt8,
		Int16:   math.MaxInt16,
		Int32:   math.MaxInt32,
		Int64:   math.MaxInt64,
		Uint:    math.MaxUint32,
		Uint8:   math.MaxUint8,
		Uint16:  math.MaxUint16,
		Uint32:  math.MaxUint32,
		Uint64:  math.MaxUint32,
		Float32: math.MaxFloat32,
		Float64: math.MaxFloat64,
		Ptr:     &ptr,
		String:  "string",
		Struct: nested{
			Int:    0,
			String: "",
		},
		StructPtrNotNil: &nested{
			Int:    0,
			String: "",
		},
	}, cfg)
}

func (s *ConfigTestSuite) TestLoadRequired() {
	type test struct {
		Name string `config:"name,required"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	_, cerr := store.Config()
	s.EqualError(cerr, "required key 'name' for field 'Name' not found")
}

func (s *ConfigTestSuite) TestLoadOmitempty() {
	type Test struct {
		Hunyi string `config:"name,omitempty"`
		Alma  string `config:"age,omitempty"`
	}
	type st struct {
		Name []Test `config:"name,omitempty"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"name":[{"name":"asd","age":10}]}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[st](nil)
	err = Load(loader, store)
	s.Nil(err)
	_, cerr := store.Config()
	s.Nil(cerr)
}

func (s *ConfigTestSuite) TestLoadIgnored() {
	type test struct {
		Name string `config:"-"`
		Age  int    `config:"age"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"name":"name","age":10}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal(10, cfg.Age)
	s.Empty(cfg.Name)
}

func (s *ConfigTestSuite) TestBackendTagOK() {
	type test struct {
		Hunyi string `config:"hunyi,backend=store"`
		Alma  string `config:"alma,required,backend=backendCalled"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"hunyi":"megvan"}`)).Name(),
		),
			file.WithOption(backend.WithName("store")),
		),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"alma":"aaaaa"}`)).Name(),
		),
			file.WithOption(backend.WithName("backendNotCalled")),
		),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"alma":"nan"}`)).Name(),
		),
			file.WithOption(backend.WithName("backendCalled")),
		),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)

	s.Equal("nan", cfg.Alma)
	s.Equal("megvan", cfg.Hunyi)
}

func (s *ConfigTestSuite) TestBackendTagNOK() {
	type test struct {
		Hunyi string `config:"hunyi,backend=store"`
		Alma  string `config:"alma,required,backend=backendCalled"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"hunyi":"megvan"}`)).Name(),
		),
			file.WithOption(backend.WithName("store")),
		),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"alma":"aaaaa"}`)).Name(),
		),
			file.WithOption(backend.WithName("backendNotCalled")),
		),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"affs":"nan"}`)).Name(),
		),
			file.WithOption(backend.WithName("backendCalled")),
		),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	_, cerr := store.Config()
	s.EqualError(cerr, "required key 'alma' for field 'Alma' not found")
}

func (s *ConfigTestSuite) TestTagsBadRequired() {
	type test struct {
		Key string `config:"key,rrequiredd,backend=store"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"kkkk":"megvan"}`)).Name(),
		),
			file.WithOption(backend.WithName("store")),
		),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)

	s.Equal("", cfg.Key)
}

func (s *ConfigTestSuite) TestTagsBadBackendValue() {
	type test struct {
		Key string `config:"key,backend=stor"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"key":"value"}`)).Name(),
		),
			file.WithOption(backend.WithName("store")),
		),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	_, cerr := store.Config()
	s.EqualError(cerr, "the backend: 'stor' is not supported")
}

func (s *ConfigTestSuite) TestNested() {
	type nested struct {
		Key string `config:"key"`
	}

	type test struct {
		Int    int     `config:"int"`
		String string  `config:"string"`
		Key    string  `config:"key"`
		Nested *nested `config:"nested"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"int":10,"string":"string","key":"key","nested":{"key":"nested key"}}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Nested: &nested{}}
	}})
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal(test{
		Int:    10,
		String: "string",
		Key:    "key",
		Nested: &nested{
			Key: "nested key",
		},
	}, cfg)
}

func (s *ConfigTestSuite) TestNestedRequired() {
	type nested struct {
		Asd       string `config:"asd"`
		NestedKey string `config:"key,required"`
	}

	type test struct {
		Int    int     `config:"int"`
		String string  `config:"string"`
		Key    string  `config:"key"`
		Nested *nested `config:"nested"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"int":10,"string":"string","key":"key","nested":{"asd":"nested key"}}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Nested: &nested{}}
	}})
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.EqualError(cerr, "required key 'key' for field 'NestedKey' not found")
	s.Equal(test{
		Int:    10,
		String: "string",
		Key:    "key",
		Nested: &nested{
			Asd:       "nested key",
			NestedKey: "",
		},
	}, cfg)
}

func (s *ConfigTestSuite) TestNestedYaml() {
	type nested struct {
		Key string `config:"key"`
	}

	type test struct {
		Int    int     `config:"int"`
		String string  `config:"string"`
		Key    string  `config:"key"`
		Nested *nested `config:"nested"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`int: 10
string: string
key: key
nested:
  key: nested key`)).Name(),
		), file.WithOption(backend.WithEncoder(yaml.New()))),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Nested: &nested{}}
	}})
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal(test{
		Int:    10,
		String: "string",
		Key:    "key",
		Nested: &nested{
			Key: "nested key",
		},
	}, cfg)
}

func (s *ConfigTestSuite) TestNestedToml() {
	type nested struct {
		Key string `config:"key"`
	}

	type test struct {
		Int    int     `config:"int"`
		String string  `config:"string"`
		Key    string  `config:"key"`
		Nested *nested `config:"nested"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`
int = 10
string = "string"
key = "key"
[nested]
  key = "nested key"
`)).Name(),
		), file.WithOption(backend.WithEncoder(toml.New()))),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Nested: &nested{}}
	}})
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal(test{
		Int:    10,
		String: "string",
		Key:    "key",
		Nested: &nested{
			Key: "nested key",
		},
	}, cfg)
}

func (s *ConfigTestSuite) TestLoadEnv() {
	type test struct {
		Int    int    `config:"int"`
		String string `config:"string"`
		Key    string `config:"key"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		env.New(env.WithDefaults(
			s.createFileForTest([]byte(`
STRING="string"
INT=10
KEY="key"
`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal(test{
		Int:    10,
		String: "string",
		Key:    "key",
	}, cfg)
}

func (s *ConfigTestSuite) TestLoadEnvWithStripPrefixes() {
	type test struct {
		Int    int    `config:"int"`
		String string `config:"string"`
		Key    string `config:"key"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		env.New(env.WithDefaults(
			s.createFileForTest([]byte(`
AA_STRING="string"
AA_INT=10
AA_KEY="key"
BB_Key="aaaa"
`)).Name(),
		), env.WithStripPrefix("AA_")),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal(test{
		Int:    10,
		String: "string",
		Key:    "key",
	}, cfg)
}

// TestLoadEnvStringBool: an env value is a string, and a bool field reads it.
func (s *ConfigTestSuite) TestLoadEnvStringBool() {
	type test struct {
		Debug bool `config:"debug"`
	}
	loader := s.envLoader("CFGTEST_DEBUG=true\n")

	s.Equal(test{Debug: true}, loadConfig(s, loader, NewStore[test](nil)))
}

func (s *ConfigTestSuite) TestLoadEnvOneAsTrue() {
	type test struct {
		Debug bool `config:"debug"`
	}
	loader := s.envLoader("CFGTEST_DEBUG=1\n")

	s.Equal(test{Debug: true}, loadConfig(s, loader, NewStore[test](nil)))
}

// TestLoadEnvYamlEncoderInt: the encoder of an env source does not change how
// its string values decode.
func (s *ConfigTestSuite) TestLoadEnvYamlEncoderInt() {
	type test struct {
		Port int `config:"port"`
	}
	loader := s.envLoader("CFGTEST_PORT=8080\n", env.WithOption(backend.WithEncoder(yaml.New())))

	s.Equal(test{Port: 8080}, loadConfig(s, loader, NewStore[test](nil)))
}

// TestLoadYamlLeavesDecodeLoosely: the leaves of a YAML document decode like
// those of a JSON one: a string into an int or a bool, a number into a string.
func (s *ConfigTestSuite) TestLoadYamlLeavesDecodeLoosely() {
	type test struct {
		Port  int    `config:"port"`
		Debug bool   `config:"debug"`
		Name  string `config:"name"`
	}
	loader := s.encodedLoader("port: \"8080\"\ndebug: \"TRUE\"\nname: 42\n", yaml.New())

	s.Equal(test{Port: 8080, Debug: true, Name: "42"}, loadConfig(s, loader, NewStore[test](nil)))
}

// TestLoadYamlNumberIntoStringIsReencoded: YAML parses 1.10 as a number before
// the loader sees it, so a string field receives the number re-encoded, not
// the text as written.
func (s *ConfigTestSuite) TestLoadYamlNumberIntoStringIsReencoded() {
	type test struct {
		Version string `config:"version"`
	}
	loader := s.encodedLoader("version: 1.10\n", yaml.New())

	s.Equal(test{Version: "1.1"}, loadConfig(s, loader, NewStore[test](nil)))
}

func (s *ConfigTestSuite) TestLoadTomlLeavesDecodeLoosely() {
	type test struct {
		Port  int    `config:"port"`
		Debug bool   `config:"debug"`
		Name  string `config:"name"`
	}
	loader := s.encodedLoader("port = \"8080\"\ndebug = \"TRUE\"\nname = 42\n", toml.New())

	s.Equal(test{Port: 8080, Debug: true, Name: "42"}, loadConfig(s, loader, NewStore[test](nil)))
}

// TestLoadYamlFileNonStringKeys: a YAML mapping key that is not a string loads
// as its string form instead of failing the whole file.
func (s *ConfigTestSuite) TestLoadYamlFileNonStringKeys() {
	type test struct {
		Codes map[string]string `config:"codes"`
	}
	loader, err := NewLoader(s.ctx, s.yamlFile("codes: {404: x}\n"))
	s.Require().NoError(err)

	s.Equal(test{Codes: map[string]string{"404": "x"}}, loadConfig(s, loader, NewStore[test](nil)))
}

// TestLoadYamlFileNaN: JSON has no NaN, so the file is unusable; the error
// names the key path, not the value.
func (s *ConfigTestSuite) TestLoadYamlFileNaN() {
	_, err := NewLoader(s.ctx, s.yamlFile("db:\n  ratio: .nan\n"))

	s.EqualError(err, `yaml number at ".db.ratio" is NaN or infinite, JSON cannot represent it`)
}

func (s *ConfigTestSuite) TestTagsBadTagsOrder() {
	type test struct {
		Key string `config:"backend=store,key"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"key":"value"}`)).Name(),
		),
			file.WithOption(backend.WithName("store")),
		),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)

	s.Equal("", cfg.Key)
}

// TestWatch: content a watched source delivers reloads the loaded stores.
func (s *ConfigTestSuite) TestWatch() {
	type test struct {
		Name string `config:"name,required"`
		Age  int    `config:"age,required"`
	}
	src := newWatchedSource("watched", `{"name":"name","age":10}`)
	loader, err := NewLoader(s.ctx, src)
	s.Require().NoError(err)
	store := NewStore[test](nil)
	s.Equal(test{Name: "name", Age: 10}, loadConfig(s, loader, store))

	s.deliver(src, `{"name":"name2","age":10}`)

	cfg, cerr := store.Config()
	s.NoError(cerr)
	s.Equal(test{Name: "name2", Age: 10}, cfg)
}

// TestNewLoaderSourceErrorStopsWatchers: when a source fails, NewLoader stops
// the watchers it has created and starts none of them.
func (s *ConfigTestSuite) TestNewLoaderSourceErrorStopsWatchers() {
	good := newWatchedSource("good", `{"key":"value"}`)
	bad := newWatchedSource("bad", `{}`)
	bad.readErr = errors.New("bad: unreachable")

	loader, err := NewLoader(s.ctx, good, bad)

	s.Nil(loader)
	s.EqualError(err, "bad: unreachable")
	s.Equal(int32(1), good.reads.Load())
	s.Equal(int32(1), bad.reads.Load())
	s.Equal(int32(0), good.watcher.watches.Load())
	s.Equal(int32(1), good.watcher.stops.Load())
	s.Equal(int32(0), bad.watcher.watches.Load())
}

// TestAddSourceKeepsGoodSources: AddSource loads and watches the sources that
// start, and reports the error of the one that does not.
func (s *ConfigTestSuite) TestAddSourceKeepsGoodSources() {
	type test struct {
		Key string `config:"key"`
	}
	loader, err := NewLoader(s.ctx)
	s.Require().NoError(err)
	store := NewStore[test](nil)
	s.Require().NoError(Load(loader, store))
	good := newWatchedSource("good", `{"key":"value"}`)
	bad := newWatchedSource("bad", `{}`)
	bad.readErr = errors.New("bad: unreachable")

	err = loader.AddSource(good, bad)

	s.EqualError(err, "source loading errors: bad: unreachable")
	s.ErrorIs(err, bad.readErr)
	s.Equal([]backend.Backend{good}, loader.backend)
	s.Len(loader.maps, 1)
	s.Equal(int32(1), good.watcher.watches.Load())
	cfg, cerr := store.Config()
	s.NoError(cerr)
	s.Equal(test{Key: "value"}, cfg)
	s.deliver(good, `{"key":"changed"}`)
	cfg, cerr = store.Config()
	s.NoError(cerr)
	s.Equal(test{Key: "changed"}, cfg)
}

// TestAddSourceWatcherErrorLeavesNoContent: a source whose watcher cannot be
// created is left out entirely, its first content included.
func (s *ConfigTestSuite) TestAddSourceWatcherErrorLeavesNoContent() {
	loader, err := NewLoader(s.ctx)
	s.Require().NoError(err)
	bad := newWatchedSource("bad", `{"key":"value"}`)
	bad.watcherErr = errors.New("bad: no watcher")

	err = loader.AddSource(bad)

	s.EqualError(err, "source loading errors: bad: no watcher")
	s.Empty(loader.backend)
	s.Empty(loader.maps)
	s.Equal(int32(0), bad.watcher.watches.Load())
}

func (s *ConfigTestSuite) TestArray() {
	type nested2 struct {
		StringName string `config:"strings"`
	}
	type nested struct {
		NestedInt  int      `config:"ints"`
		IntPointer *int     `config:"intpointer"`
		Nested     *nested2 `config:"nes"`
	}
	type test struct {
		ModuleName *string  `config:"module,required"`
		Int        []nested `config:"int,required"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	f := s.createFileForTest([]byte(`{"module":"name","int":[{"ints":10,"intpointer": 10,"nes":{"strings":"asd"}}, {"ints":11,"nes":{"strings":"qwe"}}]}`))
	err = loader.AddSource(
		file.New(file.WithPath(
			f.Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("asd", cfg.Int[0].Nested.StringName)
	s.Equal("qwe", cfg.Int[1].Nested.StringName)
}

func (s *ConfigTestSuite) TestArrayYaml() {
	type item struct {
		Name string `config:"name"`
		Age  int    `config:"age"`
	}
	type test struct {
		Items []item `config:"items"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`items:
  - name: a
    age: 1
  - name: b
    age: 2
`)).Name(),
		), file.WithOption(backend.WithEncoder(yaml.New()))),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Len(cfg.Items, 2)
	s.Equal("a", cfg.Items[0].Name)
	s.Equal(1, cfg.Items[0].Age)
	s.Equal("b", cfg.Items[1].Name)
	s.Equal(2, cfg.Items[1].Age)
}

func (s *ConfigTestSuite) TestArrayToml() {
	type item struct {
		Name string `config:"name"`
		Age  int    `config:"age"`
	}
	type test struct {
		Items []item `config:"items"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`
[[items]]
name = "a"
age = 1
[[items]]
name = "b"
age = 2
`)).Name(),
		), file.WithOption(backend.WithEncoder(toml.New()))),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Len(cfg.Items, 2)
	s.Equal("a", cfg.Items[0].Name)
	s.Equal(1, cfg.Items[0].Age)
	s.Equal("b", cfg.Items[1].Name)
	s.Equal(2, cfg.Items[1].Age)
}

// TestPrecedence verifies that when several sources provide the same key and
// no backend is pinned, the first registered source wins deterministically
// (regardless of Go's random map iteration order).
func (s *ConfigTestSuite) TestPrecedence() {
	type test struct {
		Key string `config:"key"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"key":"first"}`)).Name(),
		), file.WithOption(backend.WithName("first"))),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"key":"second"}`)).Name(),
		), file.WithOption(backend.WithName("second"))),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("first", cfg.Key)
}

// testCrypto returns a deterministic-key crypto for the encrypted-value tests.
func (s *ConfigTestSuite) testCrypto(firstByte byte) *crypto.Crypto {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	key[0] = firstByte
	ring := s.createFileForTest([]byte("test: " + base64.StdEncoding.EncodeToString(key) + "\n"))
	c, err := crypto.New(ring.Name(), func(key []byte) (crypto.Decrypter, error) {
		return aesgcm.New(key)
	})
	s.Require().NoError(err)
	return c
}

func (s *ConfigTestSuite) encryptForTest(c *crypto.Crypto, plaintext string) string {
	encoded, err := c.EncryptValue(plaintext)
	s.Require().NoError(err)
	return encoded
}

func (s *ConfigTestSuite) TestLoadEncrypted() {
	type nested struct {
		Secret string `config:"secret,encrypted"`
	}
	type test struct {
		Password  string  `config:"password,required,encrypted"`
		Plain     string  `config:"plain,encrypted"`
		PtrSecret *string `config:"ptr_secret,encrypted"`
		Nested    *nested `config:"nested"`
	}

	cr := s.testCrypto(0)
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	loader.SetCrypto(cr)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{` +
				`"password":"` + s.encryptForTest(cr, "s3cr3t") + `",` +
				`"plain":"not encrypted",` +
				`"ptr_secret":"` + s.encryptForTest(cr, "ptr secret") + `",` +
				`"nested":{"secret":"` + s.encryptForTest(cr, "nested secret") + `"}` +
				`}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Nested: &nested{}}
	}})
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("s3cr3t", cfg.Password)
	s.Equal("not encrypted", cfg.Plain)
	s.Require().NotNil(cfg.PtrSecret)
	s.Equal("ptr secret", *cfg.PtrSecret)
	s.Equal("nested secret", cfg.Nested.Secret)
}

func (s *ConfigTestSuite) TestLoadEncryptedYaml() {
	type test struct {
		Password string `config:"password,encrypted"`
	}

	cr := s.testCrypto(0)
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	loader.SetCrypto(cr)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`password: `+s.encryptForTest(cr, "s3cr3t"))).Name(),
		), file.WithOption(backend.WithEncoder(yaml.New()))),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("s3cr3t", cfg.Password)
}

func (s *ConfigTestSuite) TestLoadEncryptedNoDecrypter() {
	type test struct {
		Password string `config:"password,encrypted"`
	}

	cr := s.testCrypto(0)
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"password":"` + s.encryptForTest(cr, "s3cr3t") + `"}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	_, cerr := store.Config()
	s.Require().NotNil(cerr)
	s.Contains(cerr.Error(), "no decrypter configured")
}

func (s *ConfigTestSuite) TestLoadEncryptedWrongKey() {
	type test struct {
		Password string `config:"password,encrypted"`
	}

	cr := s.testCrypto(0)
	other := s.testCrypto(1)

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	loader.SetCrypto(other)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"password":"` + s.encryptForTest(cr, "s3cr3t") + `"}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	_, cerr := store.Config()
	s.Require().NotNil(cerr)
	s.Contains(cerr.Error(), "decrypt")
}

func (s *ConfigTestSuite) TestLoadEncryptedNonStringField() {
	type test struct {
		Age int `config:"age,encrypted"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	loader.SetCrypto(s.testCrypto(0))
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"age":"10"}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	err = Load(loader, store)
	s.Nil(err)
	_, cerr := store.Config()
	s.Require().NotNil(cerr)
	s.Contains(cerr.Error(), "requires a string or *string field")
}

// TestNestedWithUnexportedField: a nested struct whose first field is
// unexported used to panic (reflect.Set on an unexported field), because
// subfields were written back by their slice position instead of spec.index.
func (s *ConfigTestSuite) TestNestedWithUnexportedField() {
	type inner struct {
		hidden string
		A      string `config:"a"`
		B      int    `config:"b"`
	}
	type test struct {
		Nested inner  `config:"nested"`
		Ptr    *inner `config:"ptr"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"a":"x","b":1},"ptr":{"a":"y","b":2}}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("x", cfg.Nested.A)
	s.Equal(1, cfg.Nested.B)
	s.Require().NotNil(cfg.Ptr)
	s.Equal("y", cfg.Ptr.A)
	s.Equal(2, cfg.Ptr.B)
	_ = inner{}.hidden
}

// TestNestedWithIgnoredField: a config:"-" scalar between two tagged fields
// used to shift the write-back target, silently landing values in the wrong
// (same-typed) field.
func (s *ConfigTestSuite) TestNestedWithIgnoredField() {
	type inner struct {
		Skip string `config:"-"`
		A    string `config:"a"`
	}
	type test struct {
		Nested inner `config:"nested"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"a":"value"}}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("value", cfg.Nested.A)
	s.Equal("", cfg.Nested.Skip)
}

// TestArrayWithUnexportedField: the same positional-index bug in the []struct
// list path.
func (s *ConfigTestSuite) TestArrayWithUnexportedField() {
	type item struct {
		hidden string
		Name   string `config:"name"`
		Age    int    `config:"age"`
	}
	type test struct {
		Items []item `config:"items"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"items":[{"name":"a","age":1},{"name":"b","age":2}]}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Require().Len(cfg.Items, 2)
	s.Equal("a", cfg.Items[0].Name)
	s.Equal(1, cfg.Items[0].Age)
	s.Equal("b", cfg.Items[1].Name)
	s.Equal(2, cfg.Items[1].Age)
	_ = item{}.hidden
}

// TestFlattenStruct: values loaded into a config:"-" struct-by-value field
// used to be silently discarded (bound to a scratch copy never written back).
func (s *ConfigTestSuite) TestFlattenStruct() {
	type inner struct {
		Host string `config:"host"`
		Port int    `config:"port"`
	}
	type test struct {
		DB   inner  `config:"-"`
		Name string `config:"name"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"host":"localhost","port":5432,"name":"svc"}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("localhost", cfg.DB.Host)
	s.Equal(5432, cfg.DB.Port)
	s.Equal("svc", cfg.Name)
}

// TestFlattenPtr: same for a pre-allocated config:"-" *struct field.
func (s *ConfigTestSuite) TestFlattenPtr() {
	type inner struct {
		Host string `config:"host"`
	}
	type test struct {
		DB *inner `config:"-"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"host":"localhost"}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{DB: &inner{}}
	}})
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Require().NotNil(cfg.DB)
	s.Equal("localhost", cfg.DB.Host)
}

// TestFlattenPtrNil: a nil config:"-" *struct field is allocated eagerly at
// bind time, so the promoted children have a real target to load into.
func (s *ConfigTestSuite) TestFlattenPtrNil() {
	type inner struct {
		Host string `config:"host"`
	}
	type test struct {
		DB *inner `config:"-"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"host":"localhost"}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Require().NotNil(cfg.DB)
	s.Equal("localhost", cfg.DB.Host)
}

// TestFlattenInsideNested: a config:"-" struct field inside a keyed nested
// struct splices extra entries into subFields; with positional write-back this
// could index past the struct's fields and panic.
func (s *ConfigTestSuite) TestFlattenInsideNested() {
	type creds struct {
		User string `config:"user"`
		Pass string `config:"pass"`
	}
	type inner struct {
		Creds creds  `config:"-"`
		Host  string `config:"host"`
	}
	type test struct {
		DB inner `config:"db"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"db":{"user":"u","pass":"p","host":"h"}}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("u", cfg.DB.Creds.User)
	s.Equal("p", cfg.DB.Creds.Pass)
	s.Equal("h", cfg.DB.Host)
}

// TestDeepNestedRequired: a required field two levels below the top-level field
// must be validated, not silently ignored.
func (s *ConfigTestSuite) TestDeepNestedRequired() {
	type deep struct {
		Need string `config:"need,required"`
	}
	type mid struct {
		Deep deep `config:"deep"`
	}
	type test struct {
		Mid mid `config:"mid"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"mid":{"deep":{}}}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	_, cerr := store.Config()
	s.EqualError(cerr, "required key 'need' for field 'Need' not found")
}

// TestListElementNestedRequired: a required field inside a struct nested within
// a list element must be validated per element.
func (s *ConfigTestSuite) TestListElementNestedRequired() {
	type inner struct {
		Need string `config:"need,required"`
	}
	type item struct {
		Inner inner `config:"inner"`
	}
	type test struct {
		Items []item `config:"items"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"items":[{"inner":{}}]}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	_, cerr := store.Config()
	// The element's required keys are validated while the list resolves, and
	// a missing one is collected with the other errors of the load.
	s.EqualError(cerr, "required key 'need' for field 'Need' not found")
}

// TestEmptyListRequiredSubfield: an empty list whose element type has a required
// field must not error — there is no element to require anything of.
func (s *ConfigTestSuite) TestEmptyListRequiredSubfield() {
	type item struct {
		Need string `config:"need,required"`
	}
	type test struct {
		Items []item `config:"items"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"items":[]}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Empty(cfg.Items)
}

// TestNestedRequiredPreservesPartial: a missing required subfield surfaces an
// error but must not discard the sibling values that did load (validation runs
// after write-back). Covers the by-value nested struct case.
func (s *ConfigTestSuite) TestNestedRequiredPreservesPartial() {
	type nested struct {
		Asd       string `config:"asd"`
		NestedKey string `config:"key,required"`
	}
	type test struct {
		Nested nested `config:"nested"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"asd":"partial"}}`)).Name(),
		)),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.EqualError(cerr, "required key 'key' for field 'NestedKey' not found")
	s.Equal("partial", cfg.Nested.Asd)
}

// TestLoadListCollectsMissingRequired: required keys missing from list
// elements stop neither the list nor the fields after it: every element and
// the sibling resolve, and each miss is reported.
func (s *ConfigTestSuite) TestLoadListCollectsMissingRequired() {
	type item struct {
		Name string `config:"name,required"`
		Port int    `config:"port,required"`
	}
	type test struct {
		Items []item `config:"items"`
		After string `config:"after"`
	}
	loader := s.memoryLoader(`{"items":[{"name":"a","port":1},{"port":2},{"name":"c"}],"after":"sibling"}`)

	cfg, err := loadSnapshot(s, loader, NewStore[test](nil))

	s.EqualError(err, "required key 'name' for field 'Name' not found\n"+
		"required key 'port' for field 'Port' not found")
	s.Equal(test{Items: []item{{Name: "a", Port: 1}, {Port: 2}, {Name: "c"}}, After: "sibling"}, cfg)
}

// TestLoadCollectsRequiredAndDecodeErrors: every missing required key and
// every decode failure of a load is reported, the missing keys first, and the
// fields without a failure still resolve.
func (s *ConfigTestSuite) TestLoadCollectsRequiredAndDecodeErrors() {
	type test struct {
		Host string `config:"host,required"`
		Port int    `config:"port"`
		User string `config:"user,required"`
		Name string `config:"name"`
	}
	loader := s.memoryLoader(`{"port":[1],"name":"n"}`)

	cfg, err := loadSnapshot(s, loader, NewStore[test](nil))

	s.EqualError(err, "required key 'host' for field 'Host' not found\n"+
		"required key 'user' for field 'User' not found\n"+
		"fuzzy decode number: not a number, string, bool or null, error found in #0 byte of ...|[1]|..., "+
		"bigger context ...|[1]|...")
	s.Equal(test{Name: "n"}, cfg)
}

// TestLoadMissingOptionalStructSkipsRequired: the required keys of a nested
// struct apply only when the struct itself is configured.
func (s *ConfigTestSuite) TestLoadMissingOptionalStructSkipsRequired() {
	type credentials struct {
		User string `config:"user,required"`
	}
	type test struct {
		Name        string      `config:"name"`
		Credentials credentials `config:"credentials"`
	}
	loader := s.memoryLoader(`{"name":"n"}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(test{Name: "n"}, cfg)
}

// TestLoadMissingOptionalPointerSkipsRequired: the same for a *struct, which
// stays nil.
func (s *ConfigTestSuite) TestLoadMissingOptionalPointerSkipsRequired() {
	type credentials struct {
		User string `config:"user,required"`
	}
	type test struct {
		Name        string       `config:"name"`
		Credentials *credentials `config:"credentials"`
	}
	loader := s.memoryLoader(`{"name":"n"}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(test{Name: "n"}, cfg)
	s.Nil(cfg.Credentials)
}

// TestLoadMissingRequiredParentReportsParentOnly: a missing required struct is
// one miss; its required children are not reported on top of it.
func (s *ConfigTestSuite) TestLoadMissingRequiredParentReportsParentOnly() {
	type credentials struct {
		User string `config:"user,required"`
	}
	type test struct {
		Credentials *credentials `config:"credentials,required"`
	}
	loader := s.memoryLoader(`{}`)

	_, err := loadSnapshot(s, loader, NewStore[test](nil))

	s.EqualError(err, "required key 'credentials' for field 'Credentials' not found")
}

// TestLoadEncryptedErrorWrapsCryptoError: the field error of a value that
// cannot be decrypted wraps the error of the crypto, so errors.Unwrap reaches
// it.
func (s *ConfigTestSuite) TestLoadEncryptedErrorWrapsCryptoError() {
	type test struct {
		Password string `config:"password,encrypted"`
	}
	envelope := s.encryptForTest(s.testCrypto(0), "s3cr3t")
	loader := s.memoryLoader(`{"password":"` + envelope + `"}`)

	_, err := loadSnapshot(s, loader, NewStore[test](nil))

	var joined interface{ Unwrap() []error }
	s.Require().ErrorAs(err, &joined)
	s.Require().Len(joined.Unwrap(), 1)
	fieldErr := joined.Unwrap()[0]
	s.EqualError(fieldErr, "field 'Password': encrypted value found but no decrypter configured")
	s.EqualError(errors.Unwrap(fieldErr), "encrypted value found but no decrypter configured")
}

// TestAddSourceErrorWrapsSourceError: the error of a source that fails its
// first read stays reachable with errors.Is.
func (s *ConfigTestSuite) TestAddSourceErrorWrapsSourceError() {
	loader, err := NewLoader(s.ctx)
	s.Require().NoError(err)
	missing := filepath.Join(s.T().TempDir(), "missing.json")

	err = loader.AddSource(file.New(file.WithPath(missing)))

	s.ErrorIs(err, fs.ErrNotExist)
	s.EqualError(err, "source loading errors: open "+missing+": no such file or directory")
}

// TestAddSourceReloadsStores: AddSource must re-resolve already-registered
// stores so a source added after Load takes effect immediately.
func (s *ConfigTestSuite) TestAddSourceReloadsStores() {
	type test struct {
		Key string `config:"key"`
	}
	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Empty(cfg.Key)

	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"key":"value"}`)).Name(),
		)),
	)
	s.Nil(err)
	cfg, cerr = store.Config()
	s.Nil(cerr)
	s.Equal("value", cfg.Key)
}

// TestNestedBackendTag: a `backend=` pin on a nested subfield is honoured, so
// the value comes from the pinned backend even when an earlier-registered
// backend also provides it.
func (s *ConfigTestSuite) TestNestedBackendTag() {
	type nested struct {
		Key string `config:"key,backend=b"`
	}
	type test struct {
		Nested *nested `config:"nested"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"key":"fromA"}}`)).Name(),
		), file.WithOption(backend.WithName("a"))),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"key":"fromB"}}`)).Name(),
		), file.WithOption(backend.WithName("b"))),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Nested: &nested{}}
	}})
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("fromB", cfg.Nested.Key)
}

// TestNestedStructMerge: without pins, a nested struct's subfields are filled
// per field from whichever backend provides them, so a struct can be assembled
// from several backends at once.
func (s *ConfigTestSuite) TestNestedStructMerge() {
	type nested struct {
		X string `config:"x"`
		Y string `config:"y"`
	}
	type test struct {
		Nested *nested `config:"nested"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"x":"fromA"}}`)).Name(),
		), file.WithOption(backend.WithName("a"))),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"y":"fromB"}}`)).Name(),
		), file.WithOption(backend.WithName("b"))),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Nested: &nested{}}
	}})
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("fromA", cfg.Nested.X)
	s.Equal("fromB", cfg.Nested.Y)
}

// TestBackendTagMultiple: a field may pin several backends; data is read from
// the first of them (in registration order) that provides the key, and other
// backends are excluded.
func (s *ConfigTestSuite) TestBackendTagMultiple() {
	type test struct {
		Key string `config:"key,backend=b,backend=c"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"key":"fromA"}`)).Name(),
		), file.WithOption(backend.WithName("a"))),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"key":"fromB"}`)).Name(),
		), file.WithOption(backend.WithName("b"))),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"key":"fromC"}`)).Name(),
		), file.WithOption(backend.WithName("c"))),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("fromB", cfg.Key)
}

// TestNestedPinnedLocksSubfields: a `backend=` pin on a nested struct locks all
// of its subfields to the same backend; a subfield's own pin cannot change it.
func (s *ConfigTestSuite) TestNestedPinnedLocksSubfields() {
	type nested struct {
		Key string `config:"key,backend=b"`
	}
	type test struct {
		Nested *nested `config:"nested,backend=a"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"key":"fromA"}}`)).Name(),
		), file.WithOption(backend.WithName("a"))),
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"nested":{"key":"fromB"}}`)).Name(),
		), file.WithOption(backend.WithName("b"))),
	)
	s.Nil(err)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Nested: &nested{}}
	}})
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Equal("fromA", cfg.Nested.Key)
}

// TestListElementPinIgnored: a []struct is atomic to the backend that supplies
// it, so an element subfield's own `backend=` pin is ignored (dropped at parse
// time) and the value is read from the list's backend rather than silently
// resolving to zero — even when the pinned backend is not registered at all.
func (s *ConfigTestSuite) TestListElementPinIgnored() {
	type item struct {
		Name string `config:"name"`
		Sec  string `config:"sec,backend=vault"` // own pin, must be ignored
	}
	type test struct {
		Items []item `config:"items"`
	}

	loader, err := NewLoader(s.ctx)
	s.Nil(err)
	err = loader.AddSource(
		file.New(file.WithPath(
			s.createFileForTest([]byte(`{"items":[{"name":"a","sec":"fromFile"}]}`)).Name(),
		), file.WithOption(backend.WithName("file"))),
	)
	s.Nil(err)
	store := NewStore[test](nil)
	s.Nil(Load(loader, store))
	cfg, cerr := store.Config()
	s.Nil(cerr)
	s.Len(cfg.Items, 1)
	s.Equal("a", cfg.Items[0].Name)
	s.Equal("fromFile", cfg.Items[0].Sec)
}

// upperName has no keyed field and decodes itself from a text value, so a
// field of this type is a leaf decoded by UnmarshalText.
type upperName struct {
	Value string
}

func (u *upperName) UnmarshalText(text []byte) error {
	u.Value = strings.ToUpper(string(text))
	return nil
}

// pair has no keyed field and decodes itself from a "first:second" JSON
// string, so a field of this type is a leaf decoded by UnmarshalJSON.
type pair struct {
	First  string
	Second string
}

func (p *pair) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	p.First, p.Second, _ = strings.Cut(text, ":")
	return nil
}

// TestLoadRecursivePointerType: a struct reaching itself through a tagged
// *struct field is a Load error instead of a stack overflow, and the store is
// not registered for reloads.
func (s *ConfigTestSuite) TestLoadRecursivePointerType() {
	type node struct {
		Name string `config:"name"`
		Next *node  `config:"next"`
	}
	loader := s.memoryLoader(`{"name":"a","next":{"name":"b"}}`)

	err := Load(loader, NewStore[node](nil))

	s.EqualError(err, "recursive type config.node at field Next is not supported")
	s.Empty(loader.backendWatcher)
	s.Empty(loader.structCache)
}

// TestLoadRecursiveListType: the same for a struct reaching itself through a
// tagged []struct field.
func (s *ConfigTestSuite) TestLoadRecursiveListType() {
	type item struct {
		Name     string `config:"name"`
		Children []item `config:"children"`
	}
	type test struct {
		Items []item `config:"items"`
	}
	loader := s.memoryLoader(`{"items":[{"name":"a","children":[{"name":"b"}]}]}`)

	err := Load(loader, NewStore[test](nil))

	s.EqualError(err, "recursive type config.item at field Children is not supported")
	s.Empty(loader.backendWatcher)
}

// TestLoadSiblingsShareType: a type used by two sibling fields is not on the
// recursion path of the other, so it is no recursive type.
func (s *ConfigTestSuite) TestLoadSiblingsShareType() {
	type endpoint struct {
		Host string `config:"host"`
	}
	type test struct {
		Primary endpoint  `config:"primary"`
		Backup  *endpoint `config:"backup"`
	}
	loader := s.memoryLoader(`{"primary":{"host":"a"},"backup":{"host":"b"}}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(test{Primary: endpoint{Host: "a"}, Backup: &endpoint{Host: "b"}}, cfg)
}

// TestLoadRecursionThroughSubConfig: a SubConfig field does not descend, so a
// type may contain itself through one and every level is loaded on demand.
func (s *ConfigTestSuite) TestLoadRecursionThroughSubConfig() {
	type tree struct {
		Name  string     `config:"name"`
		Child *SubConfig `config:"child"`
	}
	loader := s.memoryLoader(`{"name":"root","child":{"name":"leaf"}}`)
	cfg := loadConfig(s, loader, NewStore[tree](nil))

	child := &tree{}
	s.Require().NoError(cfg.Child.Load(child))

	s.Equal("root", cfg.Name)
	s.Equal(&tree{Name: "leaf"}, child)
}

// TestLoadUntaggedFieldIgnored: a field without a tag is never loaded, even
// when the source holds data under the empty key.
func (s *ConfigTestSuite) TestLoadUntaggedFieldIgnored() {
	type test struct {
		Name     string `config:"name"`
		Untagged string
	}
	loader := s.memoryLoader(`{"name":"n","":"from-empty-key"}`)
	store := NewStore[test](snapshotHandler[test]{def: func() *test {
		return &test{Untagged: "default"}
	}})

	cfg := loadConfig(s, loader, store)

	s.Equal(test{Name: "n", Untagged: "default"}, cfg)
}

// TestLoadEmptyKeyIgnored: a tag with options but no key names no data, so the
// field is skipped and its `required` option does not fail the load.
func (s *ConfigTestSuite) TestLoadEmptyKeyIgnored() {
	type test struct {
		Name  string `config:"name"`
		Token string `config:",required"`
	}
	loader := s.memoryLoader(`{"name":"n","":"from-empty-key"}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(test{Name: "n"}, cfg)
}

// TestLoadTimeField: time.Time has no keyed field, so a time.Time field decodes
// as one value.
func (s *ConfigTestSuite) TestLoadTimeField() {
	type test struct {
		When time.Time `config:"when"`
	}
	loader := s.memoryLoader(`{"when":"2026-12-17T10:30:00Z"}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(time.Date(2026, time.December, 17, 10, 30, 0, 0, time.UTC), cfg.When)
}

// TestLoadTimePointerField: the same for a *time.Time field.
func (s *ConfigTestSuite) TestLoadTimePointerField() {
	type test struct {
		When *time.Time `config:"when"`
	}
	loader := s.memoryLoader(`{"when":"2026-12-17T10:30:00Z"}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Require().NotNil(cfg.When)
	s.Equal(time.Date(2026, time.December, 17, 10, 30, 0, 0, time.UTC), *cfg.When)
}

// TestLoadKeylessStructAsLeaf: a tagged struct made only of untagged fields
// has no keyed field, so it decodes as one JSON value, by Go field names.
func (s *ConfigTestSuite) TestLoadKeylessStructAsLeaf() {
	type point struct {
		X int
		Y int
	}
	type test struct {
		Origin point `config:"origin"`
	}
	loader := s.memoryLoader(`{"origin":{"X":1,"Y":2}}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(point{X: 1, Y: 2}, cfg.Origin)
}

// TestLoadFlattenedKeylessStructAsLeaf: a struct whose only field flattens a
// keyless struct binds no keyed field either, so it is parsed as a leaf too.
func (s *ConfigTestSuite) TestLoadFlattenedKeylessStructAsLeaf() {
	type point struct {
		X int
	}
	type wrapper struct {
		Point point `config:"-"`
	}
	type test struct {
		Wrapper wrapper `config:"wrapper"`
	}
	loader := s.memoryLoader(`{"wrapper":{"Point":{"X":1}}}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(wrapper{Point: point{X: 1}}, cfg.Wrapper)
	s.Equal(handleScalar, loader.structCache[specKey{t: reflect.TypeFor[test]()}][0].handling)
}

// TestLoadTextUnmarshalerStructAsLeaf: a keyless struct that decodes itself
// from text is a leaf, decoded by its UnmarshalText.
func (s *ConfigTestSuite) TestLoadTextUnmarshalerStructAsLeaf() {
	type test struct {
		Level upperName `config:"level"`
	}
	loader := s.memoryLoader(`{"level":"debug"}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(upperName{Value: "DEBUG"}, cfg.Level)
}

// TestLoadJSONUnmarshalerStructAsLeaf: a *struct whose keyless type decodes
// itself from JSON is a leaf, decoded by its UnmarshalJSON.
func (s *ConfigTestSuite) TestLoadJSONUnmarshalerStructAsLeaf() {
	type test struct {
		Pair *pair `config:"pair"`
	}
	loader := s.memoryLoader(`{"pair":"a:b"}`)

	cfg := loadConfig(s, loader, NewStore[test](nil))

	s.Equal(&pair{First: "a", Second: "b"}, cfg.Pair)
}

// TestLoadSelfDecodingStructWithKeys: a struct that decodes itself (here by
// the methods promoted from an untagged embedded time.Time) and has a keyed
// field would have its keys silently ignored, so Load rejects it and does not
// register the store.
func (s *ConfigTestSuite) TestLoadSelfDecodingStructWithKeys() {
	type stamped struct {
		time.Time
		Name string `config:"name"`
	}
	type test struct {
		Stamp stamped `config:"stamp"`
	}
	loader := s.memoryLoader(`{"stamp":{"name":"a"}}`)

	err := Load(loader, NewStore[test](nil))

	s.EqualError(err, "type config.stamped at field Stamp decodes itself (UnmarshalJSON or UnmarshalText) "+
		"and has config keys; drop one of them")
	s.Empty(loader.backendWatcher)
	s.Empty(loader.structCache)
}

// memoryLoader returns a loader whose only source is the JSON document doc.
func (s *ConfigTestSuite) memoryLoader(doc string) *Loader {
	s.T().Helper()
	loader, err := NewLoader(s.ctx, memory.New(memory.WithDocument([]byte(doc))))
	s.Require().NoError(err)
	return loader
}

// encodedLoader returns a loader whose only source is the document doc, written
// in the format of enc.
func (s *ConfigTestSuite) encodedLoader(doc string, enc encoder.Encoder) *Loader {
	s.T().Helper()
	source := memory.New(memory.WithDocument([]byte(doc)), memory.WithOption(backend.WithEncoder(enc)))
	loader, err := NewLoader(s.ctx, source)
	s.Require().NoError(err)
	return loader
}

// yamlFile returns a file source reading the YAML document doc.
func (s *ConfigTestSuite) yamlFile(doc string) backend.Backend {
	s.T().Helper()
	path := s.createFileForTest([]byte(doc)).Name()
	return file.New(file.WithPath(path), file.WithOption(backend.WithEncoder(yaml.New())))
}

// envLoader returns a loader whose only source is an env source reading the
// CFGTEST_ variables of the dotenv file holding defaults, the prefix stripped:
// the variables of the real environment do not start with it.
func (s *ConfigTestSuite) envLoader(defaults string, opts ...env.Option) *Loader {
	s.T().Helper()
	path := s.createFileForTest([]byte(defaults)).Name()
	opts = append(opts, env.WithDefaults(path), env.WithStripPrefix("CFGTEST_"))
	loader, err := NewLoader(s.ctx, env.New(opts...))
	s.Require().NoError(err)
	return loader
}

// loadConfig loads store from loader and returns the snapshot, failing the
// test on a load error.
func loadConfig[T any](s *ConfigTestSuite, loader *Loader, store *Store[T]) T {
	s.T().Helper()
	cfg, err := loadSnapshot(s, loader, store)
	s.Require().NoError(err)
	return cfg
}

// loadSnapshot loads store from loader, failing the test on a structural Load
// error, and returns the snapshot with the error of the load.
func loadSnapshot[T any](s *ConfigTestSuite, loader *Loader, store *Store[T]) (T, error) {
	s.T().Helper()
	s.Require().NoError(Load(loader, store))
	return store.Config()
}

func (s *ConfigTestSuite) createFileForTest(data []byte) *os.File {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("file.%d", time.Now().UnixNano()))
	fh, err := os.Create(path)
	s.Nil(err)
	_, err = fh.Write(data)
	s.Nil(err)
	s.files = append(s.files, fh)
	return fh
}

// deliverLimit is a safety limit only: a passing run never reaches it.
const deliverLimit = time.Minute

// watchedSource is a test backend whose watcher the test drives: Read returns
// doc (a JSON document) or readErr, Watcher returns watcher or watcherErr.
type watchedSource struct {
	name       string
	doc        string
	readErr    error
	watcherErr error
	reads      atomic.Int32 // Read calls
	watcher    *testWatcher
}

func newWatchedSource(name, doc string) *watchedSource {
	return &watchedSource{
		name:    name,
		doc:     doc,
		watcher: &testWatcher{ch: make(chan *backend.Content)},
	}
}

func (b *watchedSource) Read() (*backend.Content, error) {
	b.reads.Add(1)
	if b.readErr != nil {
		return nil, b.readErr
	}
	return memory.New(memory.WithDocument([]byte(b.doc))).Read()
}

func (b *watchedSource) Watcher() (backend.Watcher, error) {
	if b.watcherErr != nil {
		return nil, b.watcherErr
	}
	return b.watcher, nil
}

func (b *watchedSource) String() string {
	return b.name
}

// testWatcher hands the loader the channel the test sends content on.
type testWatcher struct {
	ch      chan *backend.Content
	watches atomic.Int32 // Watch calls
	stops   atomic.Int32 // Stop calls
}

func (w *testWatcher) Watch() <-chan *backend.Content {
	w.watches.Add(1)
	return w.ch
}

func (w *testWatcher) Stop() {
	w.stops.Add(1)
}

// deliver sends doc as the new content of src and returns once the loader has
// reloaded its stores with it. The loader's watch goroutine takes the second
// send only when it is back at its receive, so after the first one is handled;
// the second carries the same content, so its reload changes nothing.
func (s *ConfigTestSuite) deliver(src *watchedSource, doc string) {
	s.T().Helper()
	c, err := memory.New(memory.WithDocument([]byte(doc))).Read()
	s.Require().NoError(err)
	for range 2 {
		select {
		case src.watcher.ch <- c:
		case <-time.After(deliverLimit):
			s.FailNow("the loader does not watch " + src.name)
		}
	}
}

/*
Run benchmarking with: go test -bench '.'
*/
func BenchmarkAddSourceJson(b *testing.B) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("file.%d", time.Now().UnixNano()))
	fh, err := os.Create(path)
	if err != nil {
		b.Fatalf("Unable to create file: %s", path)
	}
	_, err = fh.Write([]byte(`{"int":10,"string":"string","key":"key","nested":{"key":"nested key"}}`))
	if err != nil {
		b.Fatalf("Unable to write file: %s", path)
	}
	ctx := b.Context()
	loader, err := NewLoader(ctx)
	if err != nil {
		b.Fatal("Unable to create loader")
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		err = loader.AddSource(
			file.New(file.WithPath(
				fh.Name(),
			)),
		)
		if err != nil {
			b.Fatal("Unable to add source")
		}
	}
}

func BenchmarkAddSourceYaml(b *testing.B) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("file.%d", time.Now().UnixNano()))
	fh, err := os.Create(path)
	if err != nil {
		b.Fatalf("Unable to create file: %s", path)
	}
	_, err = fh.Write([]byte(`int: 10
string: string
key: key
nested:
  key: nested key`))
	if err != nil {
		b.Fatalf("Unable to write file: %s", path)
	}
	ctx := b.Context()
	loader, err := NewLoader(ctx)
	if err != nil {
		b.Fatal("Unable to create loader")
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		err = loader.AddSource(
			file.New(file.WithPath(
				fh.Name(),
			),
				file.WithOption(backend.WithEncoder(yaml.New())),
			))
		if err != nil {
			b.Fatal("Unable to add source")
		}
	}
}

func BenchmarkAddSourceToml(b *testing.B) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("file.%d", time.Now().UnixNano()))
	fh, err := os.Create(path)
	if err != nil {
		b.Fatalf("Unable to create file: %s", path)
	}
	_, err = fh.Write([]byte(`
int = 10
string = "string"
key = "key"
[nested]
  key = "nested key"
`))
	if err != nil {
		b.Fatalf("Unable to write file: %s", path)
	}
	ctx := b.Context()
	loader, err := NewLoader(ctx)
	if err != nil {
		b.Fatal("Unable to create loader")
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		err = loader.AddSource(
			file.New(file.WithPath(
				fh.Name(),
			),
				file.WithOption(backend.WithEncoder(toml.New())),
			))
		if err != nil {
			b.Fatal("Unable to add source")
		}
	}
}

type benchNested struct {
	Key string `config:"key"`
}

type benchTest struct {
	Int    int          `config:"int"`
	String string       `config:"string"`
	Key    string       `config:"key"`
	Nested *benchNested `config:"nested"`
}

func benchStore() *Store[benchTest] {
	return NewStore[benchTest](snapshotHandler[benchTest]{def: func() *benchTest {
		return &benchTest{Nested: &benchNested{}}
	}})
}

func BenchmarkLoadJson(b *testing.B) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("file.%d", time.Now().UnixNano()))
	fh, err := os.Create(path)
	if err != nil {
		b.Fatalf("Unable to create file: %s", path)
	}
	_, err = fh.Write([]byte(`{"int":10,"string":"string","key":"key","nested":{"key":"nested key"}}`))
	if err != nil {
		b.Fatalf("Unable to write file: %s", path)
	}
	ctx := b.Context()
	loader, err := NewLoader(ctx)
	if err != nil {
		b.Fatal("Unable to create loader")
	}
	err = loader.AddSource(
		file.New(file.WithPath(
			fh.Name(),
		)),
	)
	if err != nil {
		b.Fatal("Unable to add source")
	}
	store := benchStore()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		err = Load(loader, store)
		if err != nil {
			b.Fatal("Unable to load")
		}
		if _, cerr := store.Config(); cerr != nil {
			b.Fatal("Loading error")
		}
	}
}

func BenchmarkLoadYaml(b *testing.B) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("file.%d", time.Now().UnixNano()))
	fh, err := os.Create(path)
	if err != nil {
		b.Fatalf("Unable to create file: %s", path)
	}
	_, err = fh.Write([]byte(`
int: 10
string: string
key: key
nested:
  key: nested key
`))
	if err != nil {
		b.Fatalf("Unable to write file: %s", path)
	}
	ctx := b.Context()
	loader, err := NewLoader(ctx)
	if err != nil {
		b.Fatal("Unable to create loader")
	}
	err = loader.AddSource(
		file.New(file.WithPath(
			fh.Name(),
		), file.WithOption(backend.WithEncoder(yaml.New()))),
	)
	if err != nil {
		b.Fatal("Unable to add source")
	}
	store := benchStore()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		err = Load(loader, store)
		if err != nil {
			b.Fatal("Unable to load")
		}
		if _, cerr := store.Config(); cerr != nil {
			b.Fatal("Loading error")
		}
	}
}

func BenchmarkLoadToml(b *testing.B) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("file.%d", time.Now().UnixNano()))
	fh, err := os.Create(path)
	if err != nil {
		b.Fatalf("Unable to create file: %s", path)
	}
	_, err = fh.Write([]byte(`
int = 10
string = "string"
key = "key"
[nested]
  key = "nested key"
`))
	if err != nil {
		b.Fatalf("Unable to write file: %s", path)
	}
	ctx := b.Context()
	loader, err := NewLoader(ctx)
	if err != nil {
		b.Fatal("Unable to create loader")
	}
	err = loader.AddSource(
		file.New(file.WithPath(
			fh.Name(),
		), file.WithOption(backend.WithEncoder(toml.New()))),
	)
	if err != nil {
		b.Fatal("Unable to add source")
	}
	store := benchStore()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		err = Load(loader, store)
		if err != nil {
			b.Fatal("Unable to load")
		}
		if _, cerr := store.Config(); cerr != nil {
			b.Fatal("Loading error")
		}
	}
}
