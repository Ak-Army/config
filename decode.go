package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	jsoniter "github.com/json-iterator/go"

	"github.com/Ak-Army/config/encoder"
)

var (
	errNotObject = errors.New("value is not a JSON object or null")
	errNotList   = errors.New("value is not a JSON array or null")
)

// unmarshalLeaf decodes the leaf value v of a source into to with leafJSON.
// Every encoder and backend hands the loader its values as json.RawMessage, so
// a leaf decodes the same way whichever source it came from.
func unmarshalLeaf(v any, to any) error {
	raw, err := rawJSON(v)
	if err != nil {
		return err
	}
	return leafJSON.Unmarshal(raw, to)
}

// splitObject splits the sub-document v, a JSON object, into its members, each
// kept as json.RawMessage for a later unmarshalLeaf, splitObject or splitList.
// A null is an empty object.
func splitObject(v any) (encoder.Data, error) {
	raw, err := rawJSON(v)
	if err != nil {
		return nil, err
	}
	iter := leafJSON.BorrowIterator(raw)
	defer leafJSON.ReturnIterator(iter)
	return readObject(iter)
}

// splitList splits the sub-document v, a JSON array of objects, into the
// members of each element the way splitObject splits one object. A null is an
// empty list.
func splitList(v any) ([]encoder.Data, error) {
	raw, err := rawJSON(v)
	if err != nil {
		return nil, err
	}
	iter := leafJSON.BorrowIterator(raw)
	defer leafJSON.ReturnIterator(iter)
	if next := iter.WhatIsNext(); next != jsoniter.ArrayValue && next != jsoniter.NilValue {
		return nil, errNotList
	}
	var list []encoder.Data
	for iter.ReadArray() {
		item, err := readObject(iter)
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, iterError(iter)
}

// readObject reads the object or null the iterator is at into its members.
func readObject(iter *jsoniter.Iterator) (encoder.Data, error) {
	if next := iter.WhatIsNext(); next != jsoniter.ObjectValue && next != jsoniter.NilValue {
		return nil, errNotObject
	}
	data := make(encoder.Data)
	// ReadMapCB instead of a ReadObject loop: ReadObject returns "" both for the
	// end of the object and for an empty-string key, which would silently drop
	// the rest of the object.
	iter.ReadMapCB(func(it *jsoniter.Iterator, key string) bool {
		data[key] = json.RawMessage(it.SkipAndReturnBytes())
		return true
	})
	return data, iterError(iter)
}

// rawJSON returns the JSON text of the source value v.
func rawJSON(v any) (json.RawMessage, error) {
	raw, ok := v.(json.RawMessage)
	if !ok {
		return nil, fmt.Errorf("source value of type %T is not a json.RawMessage", v)
	}
	return raw, nil
}

// iterError returns the error of the iterator; the end of the input is none.
func iterError(iter *jsoniter.Iterator) error {
	if iter.Error != nil && !errors.Is(iter.Error, io.EOF) {
		return iter.Error
	}
	return nil
}
