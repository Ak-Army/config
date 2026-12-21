package toml

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Ak-Army/config/encoder"
)

type tomlEncoder struct{}

func New() encoder.Encoder {
	return tomlEncoder{}
}

func (t tomlEncoder) Encode(v any) ([]byte, error) {
	b := bytes.NewBuffer(nil)
	err := toml.NewEncoder(b).Encode(v)
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// DecodeData parses a TOML document and re-encodes each top-level value as
// JSON, like the yaml encoder: the loader decodes every value from the neutral
// json.RawMessage representation.
func (t tomlEncoder) DecodeData(text []byte) (encoder.Data, error) {
	table, err := decodeTable(text)
	if err != nil {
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

// DecodeValue parses a single TOML value into a plain Go value. TOML has no
// bare-scalar document — the top level must be a table (key = value pairs) — so
// a scalar or bare array returns an error; use YAML or JSON for scalar leaves.
func (t tomlEncoder) DecodeValue(text []byte) (any, error) {
	table, err := decodeTable(text)
	if err != nil {
		return nil, err
	}
	return table, nil
}

// decodeTable parses a TOML document into its top-level table. A NaN or
// infinite number is an error naming its key path, checked here because the
// error of a later json.Marshal has no location.
func decodeTable(text []byte) (map[string]any, error) {
	table := make(map[string]any)
	if err := toml.Unmarshal(text, &table); err != nil {
		return nil, err
	}
	if err := checkTable(table, "."); err != nil {
		return nil, err
	}
	return table, nil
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
