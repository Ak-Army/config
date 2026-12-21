package toml

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config/encoder"
)

type TomlTestSuite struct {
	suite.Suite
}

func TestToml(t *testing.T) {
	suite.Run(t, new(TomlTestSuite))
}

// TestDecodeDataRawMessageLeaves: the values of a TOML document reach the
// loader as JSON, like those of every other encoder.
func (s *TomlTestSuite) TestDecodeDataRawMessageLeaves() {
	data, err := New().DecodeData([]byte("a = 1\nb = \"two\"\n[t]\nk = \"v\"\n"))
	s.Require().NoError(err)
	s.Equal(encoder.Data{
		"a": json.RawMessage(`1`),
		"b": json.RawMessage(`"two"`),
		"t": json.RawMessage(`{"k":"v"}`),
	}, data)
}

func (s *TomlTestSuite) TestDecodeDataEmptyDocument() {
	data, err := New().DecodeData([]byte(""))
	s.Require().NoError(err)
	s.Equal(encoder.Data{}, data)
}

func (s *TomlTestSuite) TestDecodeDataInvalidDocument() {
	_, err := New().DecodeData([]byte("a = "))
	s.Error(err)
}

func (s *TomlTestSuite) TestDecodeDataRejectsNaN() {
	_, err := New().DecodeData([]byte("a = 1\n[db]\nratio = nan"))
	s.EqualError(err, `toml number at ".db.ratio" is NaN or infinite, JSON cannot represent it`)
}

// TestDecodeDataArrayOfTables: an array of tables reaches the loader as a JSON
// array of objects, which it splits per element.
func (s *TomlTestSuite) TestDecodeDataArrayOfTables() {
	data, err := New().DecodeData([]byte("[[items]]\nname = \"a\"\nage = 1\n[[items]]\nname = \"b\"\nage = 2\n"))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"items": json.RawMessage(`[{"age":1,"name":"a"},{"age":2,"name":"b"}]`)}, data)
}

// TestDecodeValue covers the single-value parse path: a TOML table parses, while
// a bare scalar is an error because TOML has no bare-scalar document.
func (s *TomlTestSuite) TestDecodeValue() {
	enc := New()

	v, err := enc.DecodeValue([]byte("name = \"cfg\"\nport = 5432"))
	s.Require().NoError(err)
	b, err := json.Marshal(v)
	s.Require().NoError(err)
	s.Require().JSONEq(`{"name":"cfg","port":5432}`, string(b))

	_, err = enc.DecodeValue([]byte(`localhost`))
	s.Require().Error(err)
}

func (s *TomlTestSuite) TestDecodeValueAcceptsFiniteFloatsInArraysOfTables() {
	v, err := New().DecodeValue([]byte("ratios = [0.5, 1.5]\n[[items]]\nw = 2.5"))
	s.Require().NoError(err)
	b, err := json.Marshal(v)
	s.Require().NoError(err)
	s.JSONEq(`{"ratios":[0.5,1.5],"items":[{"w":2.5}]}`, string(b))
}

func (s *TomlTestSuite) TestDecodeValueRejectsNaN() {
	_, err := New().DecodeValue([]byte("x = nan"))
	s.EqualError(err, `toml number at ".x" is NaN or infinite, JSON cannot represent it`)
}

func (s *TomlTestSuite) TestDecodeValueRejectsInfInTable() {
	_, err := New().DecodeValue([]byte("[db]\nratio = inf"))
	s.EqualError(err, `toml number at ".db.ratio" is NaN or infinite, JSON cannot represent it`)
}

func (s *TomlTestSuite) TestDecodeValueRejectsNaNInArray() {
	_, err := New().DecodeValue([]byte("ratios = [0.5, -nan]"))
	s.EqualError(err, `toml number at ".ratios[1]" is NaN or infinite, JSON cannot represent it`)
}

func (s *TomlTestSuite) TestDecodeValueRejectsInfInArrayOfTables() {
	_, err := New().DecodeValue([]byte("[[items]]\nw = 1.0\n[[items]]\nw = -inf"))
	s.EqualError(err, `toml number at ".items[1].w" is NaN or infinite, JSON cannot represent it`)
}
