package yaml

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"
)

type YamlTestSuite struct {
	suite.Suite
}

func TestYaml(t *testing.T) {
	suite.Run(t, new(YamlTestSuite))
}

func (s *YamlTestSuite) TestDecodeData() {
	enc := New()
	data, err := enc.DecodeData([]byte("a: 1\nb: two\n"))
	s.Require().NoError(err)
	var b string
	s.Require().NoError(enc.Decode(data["b"], &b))
	s.Require().Equal("two", b)
}

// TestDecodeDataYAML11Scalars ensures unquoted yes/no/on/off stay strings
// (YAML 1.2 semantics) instead of being resolved to booleans as yaml.v2 did.
func (s *YamlTestSuite) TestDecodeDataYAML11Scalars() {
	enc := New()
	data, err := enc.DecodeData([]byte("region: no\nenabled: true\n"))
	s.Require().NoError(err)
	var region string
	s.Require().NoError(enc.Decode(data["region"], &region))
	s.Require().Equal("no", region)
	var enabled bool
	s.Require().NoError(enc.Decode(data["enabled"], &enabled))
	s.Require().True(enabled)
}

// TestDecodeDataList covers the list decoding path, which previously wrote
// into a nil map and panicked.
func (s *YamlTestSuite) TestDecodeDataList() {
	enc := New()
	list, err := enc.DecodeDataList([]byte("- name: a\n  age: 1\n- name: b\n  age: 2\n"))
	s.Require().NoError(err)
	s.Require().Len(list, 2)
	var age int
	s.Require().NoError(enc.Decode(list[0]["age"], &age))
	s.Require().Equal(1, age)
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
