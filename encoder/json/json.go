package json

import (
	"bytes"
	"encoding/json"
	"io"

	jsoniter "github.com/json-iterator/go"

	"github.com/Ak-Army/config/encoder"
)

type jsonEncoder struct{}

func New() encoder.Encoder {
	return jsonEncoder{}
}

func (j jsonEncoder) Encode(v any) ([]byte, error) {
	return jsoniter.Marshal(v)
}

// DecodeData splits a JSON object into its top-level members, keeping each
// value as a raw message. It streams the object with a single iterator so only
// one map is built and no intermediate map[string]json.RawMessage is boxed into
// interface values.
func (j jsonEncoder) DecodeData(text []byte) (encoder.Data, error) {
	iter := jsoniter.ConfigDefault.BorrowIterator(text)
	defer jsoniter.ConfigDefault.ReturnIterator(iter)

	encoderData := make(encoder.Data)
	// A JSON null decodes to an empty object, mirroring Unmarshal into a map.
	if iter.WhatIsNext() == jsoniter.NilValue {
		iter.ReadNil()
		return encoderData, iterErr(iter)
	}
	// ReadMapCB instead of a ReadObject loop: ReadObject returns "" both for
	// end-of-object and for a genuine empty-string key, which would silently
	// drop the rest of the object.
	iter.ReadMapCB(func(it *jsoniter.Iterator, field string) bool {
		encoderData[field] = json.RawMessage(it.SkipAndReturnBytes())
		return true
	})
	if err := iterErr(iter); err != nil {
		return nil, err
	}
	return encoderData, nil
}

// DecodeValue parses a single JSON value (object, array or scalar) into a plain
// Go value. Numbers are kept as json.Number so they survive a later re-marshal
// (e.g. by the consul backend) without float64 precision loss.
func (j jsonEncoder) DecodeValue(text []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// iterErr returns the iterator error, treating a clean end of input as success.
func iterErr(iter *jsoniter.Iterator) error {
	if iter.Error != nil && iter.Error != io.EOF {
		return iter.Error
	}
	return nil
}

func (j jsonEncoder) String() string {
	return "json"
}
