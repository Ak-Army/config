package yaml

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Ak-Army/config/encoder"
)

type yamlEncoder struct{}

func New() encoder.Encoder {
	return yamlEncoder{}
}

func (y yamlEncoder) Encode(v any) ([]byte, error) {
	return yaml.Marshal(v)
}

func (y yamlEncoder) Decode(data any, v any) error {
	if d, ok := data.(json.RawMessage); ok {
		return json.Unmarshal(d, v)
	}
	return fmt.Errorf("unknown data type %s", reflect.TypeOf(data))
}

// DecodeData parses YAML with yaml.v3 (YAML 1.2: only true/false are booleans,
// so unquoted yes/no/on/off stay strings) and re-encodes each top-level value
// as JSON, matching the json.RawMessage representation Decode expects.
func (y yamlEncoder) DecodeData(data any) (encoder.Data, error) {
	if d, ok := data.([]byte); ok {
		var yamlMap map[string]any
		if err := yaml.Unmarshal(d, &yamlMap); err != nil {
			return nil, err
		}
		return toEncoderData(yamlMap)
	}
	if d, ok := data.(json.RawMessage); ok {
		yamlMap := make(map[string]json.RawMessage)
		if err := json.Unmarshal(d, &yamlMap); err != nil {
			return nil, err
		}
		encoderData := make(encoder.Data, len(yamlMap))
		for k, v := range yamlMap {
			encoderData[k] = v
		}
		return encoderData, nil
	}
	return nil, fmt.Errorf("unknown data type %s", reflect.TypeOf(data))
}

func (y yamlEncoder) DecodeDataList(data any) ([]encoder.Data, error) {
	if d, ok := data.([]byte); ok {
		var yamlMaps []map[string]any
		if err := yaml.Unmarshal(d, &yamlMaps); err != nil {
			return nil, err
		}
		encoderData := make([]encoder.Data, len(yamlMaps))
		for i, yamlMap := range yamlMaps {
			ed, err := toEncoderData(yamlMap)
			if err != nil {
				return nil, err
			}
			encoderData[i] = ed
		}
		return encoderData, nil
	}
	if d, ok := data.(json.RawMessage); ok {
		var yamlMaps []map[string]json.RawMessage
		if err := json.Unmarshal(d, &yamlMaps); err != nil {
			return nil, err
		}
		encoderData := make([]encoder.Data, len(yamlMaps))
		for i, yamlMap := range yamlMaps {
			encoderData[i] = make(encoder.Data, len(yamlMap))
			for k, v := range yamlMap {
				encoderData[i][k] = v
			}
		}
		return encoderData, nil
	}
	return nil, fmt.Errorf("unknown data type %s", reflect.TypeOf(data))
}

// DecodeValue parses a single YAML value (mapping, sequence or scalar) into a
// plain Go value that marshals into the neutral json.RawMessage representation
// the loader consumes (see the encoder.Encoder contract).
func (y yamlEncoder) DecodeValue(data any) (any, error) {
	raw, ok := rawBytes(data)
	if !ok {
		return nil, fmt.Errorf("unknown data type %s", reflect.TypeOf(data))
	}
	var v any
	if err := yaml.Unmarshal(raw, &v); err != nil {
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

// rawBytes normalises the raw representations DecodeValue accepts: a
// json.RawMessage leaf (from another backend) or native []byte source text.
func rawBytes(data any) ([]byte, bool) {
	switch d := data.(type) {
	case json.RawMessage:
		return d, true
	case []byte:
		return d, true
	default:
		return nil, false
	}
}

func (y yamlEncoder) String() string {
	return "yaml"
}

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
