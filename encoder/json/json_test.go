package json

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config/encoder"
)

type JsonTestSuite struct {
	suite.Suite
}

func TestJson(t *testing.T) {
	suite.Run(t, new(JsonTestSuite))
}

func (s *JsonTestSuite) TestEncodeDecode() {
	enc := New()
	b, err := enc.Encode(map[string]int{"a": 1})
	s.Require().NoError(err)
	data, err := enc.DecodeData(b)
	s.Require().NoError(err)
	s.Equal(encoder.Data{"a": json.RawMessage(`1`)}, data)
}

// TestDecodeDataNull mirrors the standard library: a JSON null decodes to an
// empty (non-nil) object without an error.
func (s *JsonTestSuite) TestDecodeDataNull() {
	data, err := New().DecodeData([]byte(`null`))
	s.Require().NoError(err)
	s.Require().NotNil(data)
	s.Require().Len(data, 0)
}

// TestDecodeDataEmptyKey ensures an empty-string key neither terminates the
// object scan early nor drops the keys after it.
func (s *JsonTestSuite) TestDecodeDataEmptyKey() {
	data, err := New().DecodeData([]byte(`{"":1,"a":2}`))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"": json.RawMessage(`1`), "a": json.RawMessage(`2`)}, data)
}

// TestDecodeDataNotObject checks that a non-object value is rejected.
func (s *JsonTestSuite) TestDecodeDataNotObject() {
	_, err := New().DecodeData([]byte(`"a string"`))
	s.Require().Error(err, "expected error for non-object value")
}

// TestDecodeDataNested verifies nested values are kept verbatim as raw JSON:
// the loader splits them further when it resolves a nested struct.
func (s *JsonTestSuite) TestDecodeDataNested() {
	data, err := New().DecodeData([]byte(`{"n":{"key":"v"},"l":[{"a":1}],"i":10}`))
	s.Require().NoError(err)
	s.Equal(encoder.Data{
		"n": json.RawMessage(`{"key":"v"}`),
		"l": json.RawMessage(`[{"a":1}]`),
		"i": json.RawMessage(`10`),
	}, data)
}

// TestDecodeValue covers the single-value parse path: a scalar, an object and a
// large integer that must survive re-marshalling without float64 precision loss.
func (s *JsonTestSuite) TestDecodeValue() {
	enc := New()

	v, err := enc.DecodeValue([]byte(`"localhost"`))
	s.Require().NoError(err)
	s.Require().Equal("localhost", v)

	v, err = enc.DecodeValue([]byte(`{"name":"cfg","port":5432}`))
	s.Require().NoError(err)
	b, err := json.Marshal(v)
	s.Require().NoError(err)
	s.Require().JSONEq(`{"name":"cfg","port":5432}`, string(b))

	v, err = enc.DecodeValue([]byte(`123456789012345678`))
	s.Require().NoError(err)
	b, err = json.Marshal(v)
	s.Require().NoError(err)
	s.Require().Equal("123456789012345678", string(b))
}
