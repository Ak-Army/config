package toml

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Ak-Army/config/encoder"
)

type tomlEncoder struct{}

func New() encoder.Encoder {
	return tomlEncoder{}
}

type innerToml struct {
	InnerToml []byte
}

func (d *innerToml) UnmarshalTOML(text any) error {
	var err error
	d.InnerToml, err = json.Marshal(text)
	return err
}

// UnmarshalJSON lets innerToml be used as a target when re-decoding the
// JSON representation of a TOML value (e.g. arrays of tables). It captures
// the raw JSON so scalars, objects and nested arrays are all preserved and
// can be decoded again downstream.
func (d *innerToml) UnmarshalJSON(b []byte) error {
	d.InnerToml = append(d.InnerToml[:0], b...)
	return nil
}

func (t tomlEncoder) Encode(v any) ([]byte, error) {
	b := bytes.NewBuffer(nil)
	err := toml.NewEncoder(b).Encode(v)
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (t tomlEncoder) Decode(data any, v any) error {
	if d, ok := data.(innerToml); ok {
		return json.Unmarshal(d.InnerToml, v)
	}
	if d, ok := data.(json.RawMessage); ok {
		return json.Unmarshal(d, v)
	}
	return fmt.Errorf("unknown data type %s", reflect.TypeOf(data))
}

// DecodeData parses TOML source text and re-encodes each top-level value as
// JSON, like the yaml encoder: the loader decodes every value from the neutral
// json.RawMessage representation.
func (t tomlEncoder) DecodeData(data any) (encoder.Data, error) {
	if d, ok := data.([]byte); ok {
		return decodeDocument(d)
	}
	encoderData := make(encoder.Data)
	if d, ok := data.(innerToml); ok {
		ret := make(map[string]json.RawMessage)
		err := json.Unmarshal(d.InnerToml, &ret)
		if err != nil {
			return nil, err
		}
		for k, v := range ret {
			encoderData[k] = v
		}
		return encoderData, nil
	}
	// json.RawMessage is the backend-neutral leaf representation (env, consul);
	// []byte stays reserved for TOML source text.
	if d, ok := data.(json.RawMessage); ok {
		ret := make(map[string]json.RawMessage)
		err := json.Unmarshal(d, &ret)
		if err != nil {
			return nil, err
		}
		for k, v := range ret {
			encoderData[k] = v
		}
		return encoderData, nil
	}
	return nil, fmt.Errorf("unknown data type %s", reflect.TypeOf(data))
}

// decodeDocument parses TOML source text into its top-level values, each
// re-encoded as a json.RawMessage. A NaN or infinite number is an error naming
// its key path, checked before json.Marshal, whose error has no location.
func decodeDocument(text []byte) (encoder.Data, error) {
	var table map[string]any
	if err := toml.Unmarshal(text, &table); err != nil {
		return nil, err
	}
	if err := checkTable(table, "."); err != nil {
		return nil, err
	}
	encoderData := make(encoder.Data, len(table))
	for k, v := range table {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		encoderData[k] = json.RawMessage(raw)
	}
	return encoderData, nil
}

func (t tomlEncoder) DecodeDataList(data any) ([]encoder.Data, error) {
	if d, ok := data.([]byte); ok {
		var rets []map[string]json.RawMessage
		err := toml.Unmarshal(d, &rets)
		if err != nil {
			return nil, err
		}
		encoderData := make([]encoder.Data, len(rets))
		for i, ret := range rets {
			encoderData[i] = encoder.Data{}
			for k, v := range ret {
				encoderData[i][k] = v
			}
		}
		return encoderData, nil
	}
	if d, ok := data.(innerToml); ok {
		var rets []map[string]innerToml
		err := json.Unmarshal(d.InnerToml, &rets)
		if err != nil {
			return nil, err
		}
		encoderData := make([]encoder.Data, len(rets))
		for i, ret := range rets {
			encoderData[i] = encoder.Data{}
			for k, v := range ret {
				encoderData[i][k] = v
			}
		}
		return encoderData, nil
	}
	if d, ok := data.(json.RawMessage); ok {
		var rets []map[string]json.RawMessage
		err := json.Unmarshal(d, &rets)
		if err != nil {
			return nil, err
		}
		encoderData := make([]encoder.Data, len(rets))
		for i, ret := range rets {
			encoderData[i] = encoder.Data{}
			for k, v := range ret {
				encoderData[i][k] = v
			}
		}
		return encoderData, nil
	}
	return nil, fmt.Errorf("unknown data type %s", reflect.TypeOf(data))
}

// DecodeValue parses a single TOML value into a plain Go value. TOML has no
// bare-scalar document — the top level must be a table (key = value pairs) — so
// a scalar or bare array returns an error; use YAML or JSON for scalar leaves.
func (t tomlEncoder) DecodeValue(data any) (any, error) {
	var raw []byte
	switch d := data.(type) {
	case json.RawMessage:
		raw = d
	case []byte:
		raw = d
	default:
		return nil, fmt.Errorf("unknown data type %s", reflect.TypeOf(data))
	}
	v := make(map[string]any)
	if err := toml.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if err := checkTable(v, "."); err != nil {
		return nil, err
	}
	return v, nil
}

// checkFinite keeps a decoded TOML value inside the JSON data model (see the
// encoder.Encoder contract): TOML parses nan and inf, which JSON has no form
// for, so such a number is an error naming its key path (jq style) but not
// the value.
func checkFinite(v any, path string) error {
	switch t := v.(type) {
	case map[string]any:
		return checkTable(t, path)
	case []map[string]any:
		for i, table := range t {
			if err := checkTable(table, indexPath(path, i)); err != nil {
				return err
			}
		}
	case []any:
		for i, e := range t {
			if err := checkFinite(e, indexPath(path, i)); err != nil {
				return err
			}
		}
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return fmt.Errorf("toml number at %q is NaN or infinite, JSON cannot represent it", path)
		}
	}
	return nil
}

func checkTable(table map[string]any, path string) error {
	for k, e := range table {
		if err := checkFinite(e, strings.TrimSuffix(path, ".")+"."+k); err != nil {
			return err
		}
	}
	return nil
}

func indexPath(path string, i int) string {
	return path + "[" + strconv.Itoa(i) + "]"
}

func (t tomlEncoder) String() string {
	return "toml"
}
