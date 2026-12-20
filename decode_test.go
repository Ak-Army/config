package config

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/Ak-Army/config/encoder"
)

type DecodeTestSuite struct {
	suite.Suite
}

func TestDecode(t *testing.T) {
	suite.Run(t, new(DecodeTestSuite))
}

func (s *DecodeTestSuite) TestUnmarshalLeafDecodesLoosely() {
	var port int
	s.Require().NoError(unmarshalLeaf(json.RawMessage(`"8080"`), &port))
	s.Equal(8080, port)
}

func (s *DecodeTestSuite) TestUnmarshalLeafRejectsOtherType() {
	var port int
	err := unmarshalLeaf([]byte(`8080`), &port)
	s.EqualError(err, "source value of type []uint8 is not a json.RawMessage")
}

func (s *DecodeTestSuite) TestSplitObjectMembers() {
	data, err := splitObject(json.RawMessage(`{"a":1,"b":{"c":"d"}}`))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"a": json.RawMessage(`1`), "b": json.RawMessage(`{"c":"d"}`)}, data)
}

// An empty key ends a ReadObject loop early; every member after it is kept.
func (s *DecodeTestSuite) TestSplitObjectKeepsMembersAfterEmptyKey() {
	data, err := splitObject(json.RawMessage(`{"":1,"a":2}`))
	s.Require().NoError(err)
	s.Equal(encoder.Data{"": json.RawMessage(`1`), "a": json.RawMessage(`2`)}, data)
}

func (s *DecodeTestSuite) TestSplitObjectNull() {
	data, err := splitObject(json.RawMessage(`null`))
	s.Require().NoError(err)
	s.Equal(encoder.Data{}, data)
}

func (s *DecodeTestSuite) TestSplitObjectNotObject() {
	_, err := splitObject(json.RawMessage(`[1]`))
	s.EqualError(err, "value is not a JSON object or null")
}

func (s *DecodeTestSuite) TestSplitObjectMalformed() {
	_, err := splitObject(json.RawMessage(`{"a":1`))
	s.Error(err)
}

func (s *DecodeTestSuite) TestSplitObjectRejectsOtherType() {
	_, err := splitObject(map[string]any{})
	s.EqualError(err, "source value of type map[string]interface {} is not a json.RawMessage")
}

func (s *DecodeTestSuite) TestSplitListElements() {
	list, err := splitList(json.RawMessage(`[{"a":1},null]`))
	s.Require().NoError(err)
	s.Equal([]encoder.Data{{"a": json.RawMessage(`1`)}, {}}, list)
}

func (s *DecodeTestSuite) TestSplitListNull() {
	list, err := splitList(json.RawMessage(`null`))
	s.Require().NoError(err)
	s.Empty(list)
}

func (s *DecodeTestSuite) TestSplitListNotArray() {
	_, err := splitList(json.RawMessage(`{}`))
	s.EqualError(err, "value is not a JSON array or null")
}

func (s *DecodeTestSuite) TestSplitListElementNotObject() {
	_, err := splitList(json.RawMessage(`[1]`))
	s.EqualError(err, "value is not a JSON object or null")
}

func (s *DecodeTestSuite) TestSplitListMalformed() {
	_, err := splitList(json.RawMessage(`[{"a":1}`))
	s.Error(err)
}

func (s *DecodeTestSuite) TestSplitListRejectsOtherType() {
	_, err := splitList("x")
	s.EqualError(err, "source value of type string is not a json.RawMessage")
}
