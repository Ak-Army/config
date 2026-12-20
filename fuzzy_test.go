package config

import (
	"testing"
	"unsafe"

	jsoniter "github.com/json-iterator/go"
	"github.com/modern-go/reflect2"
	"github.com/stretchr/testify/suite"
)

type FuzzyTestSuite struct {
	suite.Suite
}

func TestFuzzy(t *testing.T) {
	suite.Run(t, new(FuzzyTestSuite))
}

// decode decodes leaf with leafJSON into a T that starts as initial.
func decode[T any](leaf string, initial T) (T, error) {
	v := initial
	err := leafJSON.Unmarshal([]byte(leaf), &v)
	return v, err
}

// requireDecode decodes leaf with leafJSON into a zero T and fails the test on
// an error.
func requireDecode[T any](s *FuzzyTestSuite, leaf string) T {
	s.T().Helper()
	var zero T
	v, err := decode(leaf, zero)
	s.Require().NoError(err)
	return v
}

// ownString is a named string type with its own UnmarshalJSON: it keeps the
// raw JSON it got.
type ownString string

func (o *ownString) UnmarshalJSON(data []byte) error {
	*o = ownString(data)
	return nil
}

// ownObject is a struct that decodes itself from JSON.
type ownObject struct{}

func (*ownObject) UnmarshalJSON([]byte) error {
	return nil
}

// textObject is a struct that decodes itself from text.
type textObject struct{}

func (*textObject) UnmarshalText([]byte) error {
	return nil
}

// stubDecoder is a decoder the extension may wrap or return as it is.
type stubDecoder struct{}

func (*stubDecoder) Decode(unsafe.Pointer, *jsoniter.Iterator) {}

func (s *FuzzyTestSuite) TestStringToInt() {
	v, err := decode(`"20"`, 0)
	s.Require().NoError(err)
	s.Equal(20, v)
}

func (s *FuzzyTestSuite) TestEmptyStringToInt() {
	v, err := decode(`""`, 7)
	s.Require().NoError(err)
	s.Equal(0, v)
}

func (s *FuzzyTestSuite) TestPaddedStringToInt() {
	s.Equal(8080, requireDecode[int](s, `" 8080 "`))
	s.Equal(8080, requireDecode[int](s, `"8080\n"`))
}

func (s *FuzzyTestSuite) TestSignedTypes() {
	s.Equal(-8, requireDecode[int](s, `"-8"`))
	s.Equal(int8(-8), requireDecode[int8](s, `"-8"`))
	s.Equal(int16(-8), requireDecode[int16](s, `"-8"`))
	s.Equal(int32(-8), requireDecode[int32](s, `"-8"`))
	s.Equal(int64(-8), requireDecode[int64](s, `"-8"`))
}

func (s *FuzzyTestSuite) TestUnsignedTypes() {
	s.Equal(uint(8), requireDecode[uint](s, `"8"`))
	s.Equal(uint8(8), requireDecode[uint8](s, `"8"`))
	s.Equal(uint16(8), requireDecode[uint16](s, `"8"`))
	s.Equal(uint32(8), requireDecode[uint32](s, `"8"`))
	s.Equal(uint64(8), requireDecode[uint64](s, `"8"`))
}

func (s *FuzzyTestSuite) TestFloatTypes() {
	s.Equal(float32(1.5), requireDecode[float32](s, `"1.5"`))
	s.Equal(1.5, requireDecode[float64](s, `"1.5"`))
}

func (s *FuzzyTestSuite) TestNumberToInt() {
	s.Equal(8080, requireDecode[int](s, `8080`))
}

func (s *FuzzyTestSuite) TestNumberToFloat() {
	s.Equal(1.5, requireDecode[float64](s, `1.5`))
}

// A number without a decimal point is parsed as an integer, so an exponent
// without one is not an int.
func (s *FuzzyTestSuite) TestExponentNumberToIntFails() {
	_, err := decode(`1e3`, 0)
	s.Error(err)
}

func (s *FuzzyTestSuite) TestBoolToInt() {
	v, err := decode(`true`, 0)
	s.Require().NoError(err)
	s.Equal(1, v)
}

func (s *FuzzyTestSuite) TestFalseToInt() {
	v, err := decode(`false`, 7)
	s.Require().NoError(err)
	s.Equal(0, v)
}

func (s *FuzzyTestSuite) TestStringToIntPointer() {
	v := requireDecode[*int](s, `"20"`)
	s.Require().NotNil(v)
	s.Equal(20, *v)
}

// extra.RegisterFuzzyDecoders, which encoder/json registered globally before
// v1.4.0, reads 12.
func (s *FuzzyTestSuite) TestInvalidStringToIntPointerFails() {
	_, err := decode(`"12abc"`, (*int)(nil))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestNullToIntPointer() {
	seven := 7
	v, err := decode(`null`, &seven)
	s.Require().NoError(err)
	s.Nil(v)
}

func (s *FuzzyTestSuite) TestStringToBoolPointer() {
	v := requireDecode[*bool](s, `"true"`)
	s.Require().NotNil(v)
	s.True(*v)
}

func (s *FuzzyTestSuite) TestNullToInt() {
	v, err := decode(`null`, 7)
	s.Require().NoError(err)
	s.Equal(0, v)
}

func (s *FuzzyTestSuite) TestObjectToIntFails() {
	_, err := decode(`{}`, 0)
	s.Error(err)
}

func (s *FuzzyTestSuite) TestInvalidStringToIntFails() {
	_, err := decode(`"12abc"`, 0)
	s.Error(err)
}

func (s *FuzzyTestSuite) TestFractionToIntTruncatesTowardsZero() {
	v, err := decode(`"-20.7"`, 0)
	s.Require().NoError(err)
	s.Equal(-20, v)
}

func (s *FuzzyTestSuite) TestInvalidFractionToIntFails() {
	_, err := decode(`"1.2.3"`, 0)
	s.Error(err)
}

func (s *FuzzyTestSuite) TestOutOfRangeInt8Fails() {
	_, err := decode(`"128"`, int8(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestOutOfRangeFractionToInt8Fails() {
	_, err := decode(`"128.0"`, int8(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestStringToUint() {
	v, err := decode(`"20"`, uint(0))
	s.Require().NoError(err)
	s.Equal(uint(20), v)
}

func (s *FuzzyTestSuite) TestNegativeUintFails() {
	_, err := decode(`"-1"`, uint(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestFractionToUint() {
	v, err := decode(`"2.5"`, uint8(0))
	s.Require().NoError(err)
	s.Equal(uint8(2), v)
}

func (s *FuzzyTestSuite) TestInvalidFractionToUintFails() {
	_, err := decode(`"1.2.3"`, uint(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestOutOfRangeFractionToUint8Fails() {
	_, err := decode(`"256.0"`, uint8(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestNegativeFractionToUintFails() {
	_, err := decode(`"-0.5"`, uint(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestStringToFloat() {
	v, err := decode(`"1.5"`, float32(0))
	s.Require().NoError(err)
	s.Equal(float32(1.5), v)
}

func (s *FuzzyTestSuite) TestInvalidStringToFloatFails() {
	_, err := decode(`"abc"`, float64(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestNaNToFloatFails() {
	_, err := decode(`"NaN"`, float64(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestOutOfRangeFloat32Fails() {
	_, err := decode(`"1e39"`, float32(0))
	s.Error(err)
}

func (s *FuzzyTestSuite) TestNumberToString() {
	v, err := decode(`20`, "")
	s.Require().NoError(err)
	s.Equal("20", v)
}

func (s *FuzzyTestSuite) TestNullToString() {
	v, err := decode(`null`, "x")
	s.Require().NoError(err)
	s.Equal("", v)
}

func (s *FuzzyTestSuite) TestArrayToStringFails() {
	_, err := decode(`[]`, "")
	s.Error(err)
}

func (s *FuzzyTestSuite) TestStringToBoolTrue() {
	upper, err := decode(`"TRUE"`, false)
	s.Require().NoError(err)
	one, err := decode(`"1"`, false)
	s.Require().NoError(err)
	s.True(upper)
	s.True(one)
}

func (s *FuzzyTestSuite) TestStringToBoolFalse() {
	zero, err := decode(`"0"`, true)
	s.Require().NoError(err)
	empty, err := decode(`""`, true)
	s.Require().NoError(err)
	s.False(zero)
	s.False(empty)
}

func (s *FuzzyTestSuite) TestPaddedStringToBool() {
	s.True(requireDecode[bool](s, `"true\n"`))
}

func (s *FuzzyTestSuite) TestNullToBool() {
	v, err := decode(`null`, true)
	s.Require().NoError(err)
	s.False(v)
}

func (s *FuzzyTestSuite) TestInvalidStringToBoolFails() {
	_, err := decode(`"yes"`, false)
	s.Error(err)
}

func (s *FuzzyTestSuite) TestNumberToBoolFails() {
	_, err := decode(`1`, false)
	s.Error(err)
}

func (s *FuzzyTestSuite) TestStructFields() {
	type server struct {
		Name  string `json:"name"`
		Port  int    `json:"port"`
		Debug bool   `json:"debug"`
	}
	v, err := decode(`{"name":"api","port":"8080","debug":true}`, server{})
	s.Require().NoError(err)
	s.Equal(server{Name: "api", Port: 8080, Debug: true}, v)
}

// jsoniter decodes a named type of a basic kind with the decoder of the
// predeclared type, so the fuzzy rules apply to it too.
func (s *FuzzyTestSuite) TestNamedIntType() {
	type port int
	v, err := decode(`" 8080\n"`, port(0))
	s.Require().NoError(err)
	s.Equal(port(8080), v)
}

func (s *FuzzyTestSuite) TestSliceElements() {
	v, err := decode(`[1,"2"]`, []int(nil))
	s.Require().NoError(err)
	s.Equal([]int{1, 2}, v)
}

func (s *FuzzyTestSuite) TestOwnUnmarshalJSONUntouched() {
	v, err := decode(`"x"`, ownString(""))
	s.Require().NoError(err)
	s.Equal(ownString(`"x"`), v)
}

func (s *FuzzyTestSuite) TestEmptyArrayToStruct() {
	type server struct {
		Name string `json:"name"`
	}
	v, err := decode(`[]`, server{Name: "api"})
	s.Require().NoError(err)
	s.Equal(server{Name: "api"}, v)
}

func (s *FuzzyTestSuite) TestEmptyArrayToMap() {
	v, err := decode(`[]`, map[string]int(nil))
	s.Require().NoError(err)
	s.Equal(map[string]int{}, v)
}

func (s *FuzzyTestSuite) TestNonEmptyArrayToStructFails() {
	type server struct {
		Name string `json:"name"`
	}
	_, err := decode(`[1]`, server{})
	s.Error(err)
}

// Checked on the extension, not through leafJSON: an application may register
// extra.RegisterFuzzyDecoders globally (commonlib does), and its global wrapper
// applies to leafJSON too and wraps a struct that decodes itself.
func (s *FuzzyTestSuite) TestEmptyArrayLeavesJSONUnmarshaler() {
	decoder := &stubDecoder{}
	got := (&fuzzyExtension{}).DecorateDecoder(reflect2.TypeOf(ownObject{}), decoder)
	s.Same(decoder, got)
}

func (s *FuzzyTestSuite) TestEmptyArrayLeavesTextUnmarshaler() {
	decoder := &stubDecoder{}
	got := (&fuzzyExtension{}).DecorateDecoder(reflect2.TypeOf(textObject{}), decoder)
	s.Same(decoder, got)
}

// This test binary links every package of the library: a string bool shows
// whether leafJSON's extension leaked into the global configs.
func (s *FuzzyTestSuite) TestGlobalConfigKeepsStrictBool() {
	var v struct {
		B bool `json:"b"`
	}
	leaf := []byte(`{"b":"true"}`)
	s.Error(jsoniter.Unmarshal(leaf, &v))
	s.Error(jsoniter.ConfigCompatibleWithStandardLibrary.Unmarshal(leaf, &v))
}

// A string int shows whether the library registers a fuzzy decoder globally,
// as encoder/json's init did with extra.RegisterFuzzyDecoders before v1.4.0.
func (s *FuzzyTestSuite) TestGlobalConfigKeepsStrictInt() {
	var v struct {
		N int `json:"n"`
	}
	leaf := []byte(`{"n":"1"}`)
	s.Error(jsoniter.Unmarshal(leaf, &v))
	s.Error(jsoniter.ConfigCompatibleWithStandardLibrary.Unmarshal(leaf, &v))
}

// BenchmarkLeafJSON measures leafJSON, the decoder of every leaf the loader
// loads, on a string leaf decoded into an int.
func BenchmarkLeafJSON(b *testing.B) {
	leaf := []byte(`"8080"`)
	b.Run("api=leafJSON", func(b *testing.B) {
		b.ReportAllocs()
		var port int
		for b.Loop() {
			if err := leafJSON.Unmarshal(leaf, &port); err != nil {
				b.Fatal(err)
			}
		}
	})
}
