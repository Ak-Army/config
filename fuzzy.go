package config

import (
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unsafe"

	jsoniter "github.com/json-iterator/go"
	"github.com/modern-go/reflect2"
)

// leafJSON decodes the leaf values of a configuration leniently. Its fuzzy
// extension is registered on this config only, so the global jsoniter configs
// of the application keep their strict decoding.
var leafJSON = newLeafJSON()

const (
	// decimalBase is the base of the integers parsed from text.
	decimalBase = 10
	// float64Bits is the bit size a fractional integer text is parsed with.
	float64Bits = 64
)

var (
	errNotNumber     = errors.New("not a valid number")
	errOutOfRange    = errors.New("value out of range")
	errNotBool       = errors.New("not a valid bool")
	errNotEmptyArray = errors.New("only an empty array decodes as an object")
)

// fuzzyDecoders holds the decoder of each exact predeclared type the fuzzy
// extension handles, and of a pointer to it. A named type is not a key, so a
// type with its own UnmarshalJSON or UnmarshalText keeps it.
var fuzzyDecoders = newFuzzyDecoders()

func newLeafJSON() jsoniter.API {
	api := jsoniter.Config{EscapeHTML: true}.Froze()
	api.RegisterExtension(&fuzzyExtension{})
	return api
}

func newFuzzyDecoders() map[reflect.Type]jsoniter.ValDecoder {
	decoders := map[reflect.Type]jsoniter.ValDecoder{}
	addDecoder[string](decoders, stringDecoder{})
	addDecoder[bool](decoders, boolDecoder{})
	addNumber(decoders, parseSigned[int])
	addNumber(decoders, parseSigned[int8])
	addNumber(decoders, parseSigned[int16])
	addNumber(decoders, parseSigned[int32])
	addNumber(decoders, parseSigned[int64])
	addNumber(decoders, parseUnsigned[uint])
	addNumber(decoders, parseUnsigned[uint8])
	addNumber(decoders, parseUnsigned[uint16])
	addNumber(decoders, parseUnsigned[uint32])
	addNumber(decoders, parseUnsigned[uint64])
	addNumber(decoders, parseFloat[float32])
	addNumber(decoders, parseFloat[float64])
	return decoders
}

// addDecoder adds the decoder of T and of *T. The pointer decoder is ours too:
// a global extra.RegisterFuzzyDecoders would otherwise decode *T for every
// jsoniter config.
func addDecoder[T any](decoders map[reflect.Type]jsoniter.ValDecoder, decoder jsoniter.ValDecoder) {
	decoders[reflect.TypeFor[T]()] = decoder
	decoders[reflect.TypeFor[*T]()] = &jsoniter.OptionalDecoder{
		ValueType:    reflect2.Type2(reflect.TypeFor[T]()),
		ValueDecoder: decoder,
	}
}

// addNumber adds the decoder of the number type T that parse returns.
func addNumber[T number](decoders map[reflect.Type]jsoniter.ValDecoder, parse func(text string, bitSize int) (T, error)) {
	addDecoder[T](decoders, numberDecoder[T]{parse: parse, bitSize: reflect.TypeFor[T]().Bits()})
}

// fuzzyExtension decodes a number from a string or a bool (true as 1), a string
// from a number, a bool from a string and an empty array as an empty struct or
// map; null as the zero value (a nil pointer). A number or bool text may be
// surrounded by white space.
//
// Adapted from extra/fuzzy_decoder.go of github.com/json-iterator/go v1.1.12
// (MIT License, Copyright (c) 2016 json-iterator); the bool decoder is new.
type fuzzyExtension struct {
	jsoniter.DummyExtension
}

func (*fuzzyExtension) CreateDecoder(typ reflect2.Type) jsoniter.ValDecoder {
	return fuzzyDecoders[typ.Type1()]
}

func (*fuzzyExtension) DecorateDecoder(typ reflect2.Type, decoder jsoniter.ValDecoder) jsoniter.ValDecoder {
	kind := typ.Kind()
	if (kind != reflect.Struct && kind != reflect.Map) || decodesItself(typ.Type1()) {
		return decoder
	}
	return emptyArrayDecoder{decoder: decoder}
}

// emptyArrayDecoder decodes an empty JSON array as an empty object.
type emptyArrayDecoder struct {
	decoder jsoniter.ValDecoder
}

func (d emptyArrayDecoder) Decode(ptr unsafe.Pointer, iter *jsoniter.Iterator) {
	if iter.WhatIsNext() != jsoniter.ArrayValue {
		d.decoder.Decode(ptr, iter)
		return
	}
	if iter.ReadArray() {
		iter.ReportError("fuzzy decode object", errNotEmptyArray.Error())
		return
	}
	empty := iter.Pool().BorrowIterator([]byte("{}"))
	defer iter.Pool().ReturnIterator(empty)
	d.decoder.Decode(ptr, empty)
}

// stringDecoder decodes a string, or the text of a number; null as "".
type stringDecoder struct{}

func (stringDecoder) Decode(ptr unsafe.Pointer, iter *jsoniter.Iterator) {
	switch iter.WhatIsNext() {
	case jsoniter.StringValue:
		*(*string)(ptr) = iter.ReadString()
	case jsoniter.NumberValue:
		*(*string)(ptr) = string(iter.ReadNumber())
	case jsoniter.NilValue:
		iter.Skip()
		*(*string)(ptr) = ""
	default:
		iter.ReportError("fuzzy decode string", "not a string, number or null")
	}
}

// boolDecoder decodes a bool, or a string strconv.ParseBool accepts without
// its surrounding white space; "" and null as false. A number is not a bool.
type boolDecoder struct{}

func (boolDecoder) Decode(ptr unsafe.Pointer, iter *jsoniter.Iterator) {
	switch iter.WhatIsNext() {
	case jsoniter.BoolValue:
		*(*bool)(ptr) = iter.ReadBool()
	case jsoniter.StringValue:
		v, err := parseBool(iter.ReadString())
		if err != nil {
			iter.ReportError("fuzzy decode bool", err.Error())
			return
		}
		*(*bool)(ptr) = v
	case jsoniter.NilValue:
		iter.Skip()
		*(*bool)(ptr) = false
	default:
		iter.ReportError("fuzzy decode bool", "not a bool, string or null")
	}
}

func parseBool(text string) (bool, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(text)
	if err != nil {
		return false, errNotBool
	}
	return v, nil
}

// numberDecoder decodes a number of type T from numberText with parse.
type numberDecoder[T number] struct {
	parse   func(text string, bitSize int) (T, error)
	bitSize int
}

type number interface {
	int | int8 | int16 | int32 | int64 | uint | uint8 | uint16 | uint32 | uint64 | float32 | float64
}

func (d numberDecoder[T]) Decode(ptr unsafe.Pointer, iter *jsoniter.Iterator) {
	text, ok := numberText(iter)
	if !ok {
		return
	}
	v, err := d.parse(text, d.bitSize)
	if err != nil {
		iter.ReportError("fuzzy decode number", err.Error())
		return
	}
	*(*T)(ptr) = v
}

// numberText returns the text a number is parsed from: a number as it is, a
// string without surrounding white space (a secret file ends in a line break),
// true and false as 1 and 0, null and "" as 0.
func numberText(iter *jsoniter.Iterator) (string, bool) {
	switch iter.WhatIsNext() {
	case jsoniter.NumberValue:
		return string(iter.ReadNumber()), true
	case jsoniter.StringValue:
		if text := strings.TrimSpace(iter.ReadString()); text != "" {
			return text, true
		}
		return "0", true
	case jsoniter.BoolValue:
		if iter.ReadBool() {
			return "1", true
		}
		return "0", true
	case jsoniter.NilValue:
		iter.Skip()
		return "0", true
	default:
		iter.ReportError("fuzzy decode number", "not a number, string, bool or null")
		return "", false
	}
}

// parseSigned parses an integer; a text with a decimal point is truncated
// towards zero.
func parseSigned[T int | int8 | int16 | int32 | int64](text string, bitSize int) (T, error) {
	if strings.IndexByte(text, '.') < 0 {
		v, err := strconv.ParseInt(text, decimalBase, bitSize)
		return T(v), numberError(err)
	}
	f, err := strconv.ParseFloat(text, float64Bits)
	if err != nil {
		return 0, numberError(err)
	}
	limit := math.Ldexp(1, bitSize-1)
	if f < -limit || f >= limit {
		return 0, errOutOfRange
	}
	return T(f), nil
}

// parseUnsigned parses a non-negative integer; a text with a decimal point is
// truncated towards zero.
func parseUnsigned[T uint | uint8 | uint16 | uint32 | uint64](text string, bitSize int) (T, error) {
	if strings.IndexByte(text, '.') < 0 {
		v, err := strconv.ParseUint(text, decimalBase, bitSize)
		return T(v), numberError(err)
	}
	f, err := strconv.ParseFloat(text, float64Bits)
	if err != nil {
		return 0, numberError(err)
	}
	if f < 0 || f >= math.Ldexp(1, bitSize) {
		return 0, errOutOfRange
	}
	return T(f), nil
}

// parseFloat parses a finite floating-point number.
func parseFloat[T float32 | float64](text string, bitSize int) (T, error) {
	v, err := strconv.ParseFloat(text, bitSize)
	if err != nil {
		return 0, numberError(err)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errNotNumber
	}
	return T(v), nil
}

// numberError replaces a strconv error, which quotes the parsed text, with a
// fixed one: a configuration value may be a secret. The decode error still
// quotes the input, because jsoniter's ReportError adds up to 10 and 50 bytes
// of the buffer around the error; dropping jsoniter's error text when a leaf is
// decoded is plan slice S11 (unmarshalLeaf).
func numberError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, strconv.ErrRange):
		return errOutOfRange
	default:
		return errNotNumber
	}
}
