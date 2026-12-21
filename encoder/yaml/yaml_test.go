package yaml

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config/encoder"
)

type YamlTestSuite struct {
	suite.Suite
}

func TestYaml(t *testing.T) {
	suite.Run(t, new(YamlTestSuite))
}

func (s *YamlTestSuite) TestDecodeData() {
	data, err := New().DecodeData([]byte("a: 1\nb: two\n"))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"a": json.RawMessage(`1`), "b": json.RawMessage(`"two"`)}, data)
}

// TestDecodeDataYAML11Scalars ensures unquoted yes/no/on/off stay strings
// (YAML 1.2 semantics) instead of being resolved to booleans as yaml.v2 did.
func (s *YamlTestSuite) TestDecodeDataYAML11Scalars() {
	data, err := New().DecodeData([]byte("region: no\nenabled: true\n"))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"region": json.RawMessage(`"no"`), "enabled": json.RawMessage(`true`)}, data)
}

func (s *YamlTestSuite) TestDecodeDataListOfMappings() {
	data, err := New().DecodeData([]byte("items:\n  - name: a\n    age: 1\n  - name: b\n    age: 2\n"))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"items": json.RawMessage(`[{"age":1,"name":"a"},{"age":2,"name":"b"}]`)}, data)
}

func (s *YamlTestSuite) TestDecodeDataStringifiesNestedNonStringKeys() {
	data, err := New().DecodeData([]byte("codes: {404: x}\n"))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"codes": json.RawMessage(`{"404":"x"}`)}, data)
}

func (s *YamlTestSuite) TestDecodeDataStringifiesTopLevelNonStringKeys() {
	data, err := New().DecodeData([]byte("404: x\n"))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"404": json.RawMessage(`"x"`)}, data)
}

func (s *YamlTestSuite) TestDecodeDataRejectsNaN() {
	_, err := New().DecodeData([]byte("db:\n  ratio: .nan\n"))
	s.EqualError(err, `yaml number at ".db.ratio" is NaN or infinite, JSON cannot represent it`)
}

func (s *YamlTestSuite) TestDecodeDataRejectsKeysWithTheSameString() {
	_, err := New().DecodeData([]byte("codes: {1: a, 1.0: b}\n"))
	s.EqualError(err, `yaml key at ".codes.1" is defined twice once keys become strings`)
}

func (s *YamlTestSuite) TestDecodeDataEmptyDocument() {
	data, err := New().DecodeData([]byte(""))
	s.Require().NoError(err)
	s.Equal(encoder.Data{}, data)
}

func (s *YamlTestSuite) TestDecodeDataNull() {
	data, err := New().DecodeData([]byte("~\n"))
	s.Require().NoError(err)
	s.Equal(encoder.Data{}, data)
}

func (s *YamlTestSuite) TestDecodeDataRejectsSequence() {
	_, err := New().DecodeData([]byte("- a\n- b\n"))
	s.EqualError(err, "yaml document is not a mapping")
}

func (s *YamlTestSuite) TestDecodeDataInvalidDocument() {
	_, err := New().DecodeData([]byte("a: [1"))
	s.Error(err)
}

// TestDecodeValue covers the single-value parse path for a native YAML scalar
// and a native YAML mapping.
func (s *YamlTestSuite) TestDecodeValue() {
	enc := New()

	v, err := enc.DecodeValue([]byte("localhost"))
	s.Require().NoError(err)
	s.Require().Equal("localhost", v)

	v, err = enc.DecodeValue([]byte("name: cfg\nport: 5432"))
	s.Require().NoError(err)
	b, err := json.Marshal(v)
	s.Require().NoError(err)
	s.Require().JSONEq(`{"name":"cfg","port":5432}`, string(b))
}

// decodeValueJSON decodes a YAML value and returns it marshalled to JSON: the
// DecodeValue contract is that the result always marshals.
func (s *YamlTestSuite) decodeValueJSON(yamlValue string) string {
	s.T().Helper()
	v, err := New().DecodeValue([]byte(yamlValue))
	s.Require().NoError(err)
	b, err := json.Marshal(v)
	s.Require().NoError(err)
	return string(b)
}

func (s *YamlTestSuite) TestDecodeValueStringifiesNonStringKeys() {
	s.JSONEq(`{"1":"a"}`, s.decodeValueJSON("{1: a}"))
}

func (s *YamlTestSuite) TestDecodeValueStringifiesNestedNonStringKeys() {
	s.JSONEq(`{"outer":{"list":[{"true":"x","2.5":"y"}]}}`, s.decodeValueJSON("outer:\n  list:\n    - {true: x, 2.5: y}"))
}

// TestDecodeValueRejectsKeysWithTheSameString: 1 and 1.0 both become "1", and
// keeping either value would be a random pick.
func (s *YamlTestSuite) TestDecodeValueRejectsKeysWithTheSameString() {
	_, err := New().DecodeValue([]byte("db: {1: a, 1.0: b}"))
	s.EqualError(err, `yaml key at ".db.1" is defined twice once keys become strings`)
}

func (s *YamlTestSuite) TestDecodeValueRejectsNullKey() {
	_, err := New().DecodeValue([]byte("db: {~: a, 2: b}"))
	s.EqualError(err, `yaml mapping at ".db" has a null key, JSON cannot represent it`)
}

func (s *YamlTestSuite) TestDecodeValueRejectsNaN() {
	_, err := New().DecodeValue([]byte(".nan"))
	s.EqualError(err, `yaml number at "." is NaN or infinite, JSON cannot represent it`)
}

func (s *YamlTestSuite) TestDecodeValueRejectsNaNInMapping() {
	_, err := New().DecodeValue([]byte("db:\n  ratio: .NaN"))
	s.EqualError(err, `yaml number at ".db.ratio" is NaN or infinite, JSON cannot represent it`)
}

func (s *YamlTestSuite) TestDecodeValueRejectsInfInList() {
	_, err := New().DecodeValue([]byte("ports:\n  - 1\n  - -.inf"))
	s.EqualError(err, `yaml number at ".ports[1]" is NaN or infinite, JSON cannot represent it`)
}

func (s *YamlTestSuite) TestDecodeValueRejectsInfUnderNonStringKey() {
	_, err := New().DecodeValue([]byte("{1: .inf}"))
	s.EqualError(err, `yaml number at ".1" is NaN or infinite, JSON cannot represent it`)
}
