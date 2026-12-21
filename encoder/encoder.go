package encoder

// Encoder parses the documents of one configuration format (JSON, YAML, TOML)
// into the backend-neutral representation the loader consumes, where every
// value is JSON text (json.RawMessage), and writes Go values in that format.
type Encoder interface {
	// Encode writes v as a document in the encoder's format.
	Encode(any) ([]byte, error)
	// DecodeData parses a document written in the encoder's format whose top
	// level is an object (a JSON object, a YAML mapping, a TOML table) into its
	// top-level members, each kept as a json.RawMessage. A JSON or YAML null
	// and an empty YAML or TOML document are an empty Data. The values follow
	// the JSON data model of DecodeValue, under the same error rules.
	DecodeData([]byte) (Data, error)
	// DecodeValue parses a single value written in the encoder's native format
	// into a plain Go value (map[string]any, []any or a scalar)
	// following the JSON data model, so the result marshals losslessly into the
	// backend-neutral json.RawMessage leaf representation the loader consumes.
	//
	// Unlike DecodeData it accepts any node — scalar, table or list — so a
	// backend that stores one document per entry (e.g. consul) can parse each
	// value in the configured format and still merge them into a path-built
	// tree. Formats without a bare-scalar document (TOML) return an error for
	// scalar input; use YAML or JSON for scalar leaves.
	//
	// The encoder is the single owner of "the value is representable in JSON":
	// a successful result always marshals with encoding/json, so the caller
	// does not check it again. Map keys are strings (YAML non-string keys are
	// converted with fmt.Sprint); a null key, two keys that convert to the same
	// string, and a NaN or infinite float are errors. Such an error names at
	// most the key path, never the value: config values may be secrets.
	DecodeValue([]byte) (any, error)
	String() string
}

// Data holds the top-level members of a document: each value is a
// json.RawMessage.
type Data map[string]any
