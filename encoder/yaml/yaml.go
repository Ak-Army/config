package yaml

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Ak-Army/config/encoder"
)

var errNotMapping = errors.New("yaml document is not a mapping")

type yamlEncoder struct{}

func New() encoder.Encoder {
	return yamlEncoder{}
}

func (y yamlEncoder) Encode(v any) ([]byte, error) {
	return yaml.Marshal(v)
}

// DecodeData parses a YAML document with yaml.v3 (YAML 1.2: only true/false
// are booleans, so unquoted yes/no/on/off stay strings) whose top level is a
// mapping, brings it into the JSON data model like DecodeValue and re-encodes
// each top-level value as JSON.
func (y yamlEncoder) DecodeData(text []byte) (encoder.Data, error) {
	v, err := y.DecodeValue(text)
	if err != nil {
		return nil, err
	}
	switch top := v.(type) {
	case nil:
		return make(encoder.Data), nil
	case map[string]any:
		return toEncoderData(top)
	default:
		return nil, errNotMapping
	}
}

// DecodeValue parses a single YAML value (mapping, sequence or scalar) into a
// plain Go value that marshals into the neutral json.RawMessage representation
// the loader consumes (see the encoder.Encoder contract).
func (y yamlEncoder) DecodeValue(text []byte) (any, error) {
	var v any
	if err := yaml.Unmarshal(text, &v); err != nil {
		return nil, err
	}
	return toJSONModel(v, ".")
}

// toJSONModel brings a decoded YAML value into the JSON data model in one walk:
// yaml.v3 decodes a mapping with a non-string key (`1: a`) into map[any]any,
// which becomes a map[string]any keyed by fmt.Sprint (see stringKey), and
// YAML's .nan/.inf, which JSON has no form for, is an error naming the key
// path (jq style) but not the value.
func toJSONModel(v any, path string) (any, error) {
	switch t := v.(type) {
	case map[string]any:
		return t, stringMapToJSONModel(t, path)
	case map[any]any:
		return anyMapToJSONModel(t, path)
	case []any:
		return t, listToJSONModel(t, path)
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil, fmt.Errorf("yaml number at %q is NaN or infinite, JSON cannot represent it", path)
		}
	}
	return v, nil
}

func stringMapToJSONModel(m map[string]any, path string) error {
	for k, e := range m {
		converted, err := toJSONModel(e, childPath(path, k))
		if err != nil {
			return err
		}
		m[k] = converted
	}
	return nil
}

func anyMapToJSONModel(m map[any]any, path string) (map[string]any, error) {
	converted := make(map[string]any, len(m))
	for k, e := range m {
		key, err := stringKey(k, path, converted)
		if err != nil {
			return nil, err
		}
		value, err := toJSONModel(e, childPath(path, key))
		if err != nil {
			return nil, err
		}
		converted[key] = value
	}
	return converted, nil
}

// stringKey converts a non-string mapping key with fmt.Sprint. A null key has
// no string form, and two keys with the same string form (1 and 1.0) would
// keep a random one of their values, so both are errors naming the path.
func stringKey(k any, path string, converted map[string]any) (string, error) {
	if k == nil {
		return "", fmt.Errorf("yaml mapping at %q has a null key, JSON cannot represent it", path)
	}
	key := fmt.Sprint(k)
	if _, ok := converted[key]; ok {
		return "", fmt.Errorf("yaml key at %q is defined twice once keys become strings", childPath(path, key))
	}
	return key, nil
}

func listToJSONModel(list []any, path string) error {
	for i, e := range list {
		converted, err := toJSONModel(e, path+"["+strconv.Itoa(i)+"]")
		if err != nil {
			return err
		}
		list[i] = converted
	}
	return nil
}

// childPath appends a mapping key to a jq-style path: "." + "db" is ".db".
func childPath(path, key string) string {
	return strings.TrimSuffix(path, ".") + "." + key
}

func (y yamlEncoder) String() string {
	return "yaml"
}

// toEncoderData re-encodes each value of a mapping already in the JSON data
// model as a json.RawMessage.
func toEncoderData(yamlMap map[string]any) (encoder.Data, error) {
	encoderData := make(encoder.Data, len(yamlMap))
	for k, v := range yamlMap {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		encoderData[k] = json.RawMessage(raw)
	}
	return encoderData, nil
}
