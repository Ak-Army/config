# config

A small, reflection-based configuration loader for Go with pluggable
**backends** (file, environment, Consul, memory) and **encoders** (JSON, YAML, TOML).
It fills a target struct from one or more sources based on `config:"..."`
struct tags, supports nested structs, slices, defaults, required keys,
per-field source pinning, and hot-reloading (watch).

## Install

```sh
go get github.com/Ak-Army/config
```

## Quick start

The easiest way to hold a configuration is the generic `config.Store`. You give
it a `Handler` that supplies the defaults (and optional post-processing) and read
the resolved value back with `Store.Config()` — the store takes care of the
snapshot plumbing and locking for you.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/Ak-Army/config"
	"github.com/Ak-Army/config/backend/env"
	"github.com/Ak-Army/config/backend/file"
)

type Settings struct {
	Host    string        `config:"host,required"`
	Port    int           `config:"port"`
	Timeout time.Duration `config:"timeout"`
}

// Settings is its own config.Handler[Settings]: Default supplies the defaults
// and Set post-processes the resolved snapshot.
func (*Settings) Default() *Settings {
	return &Settings{Port: 8080, Timeout: 30}
}

func (*Settings) Set(s *Settings) {
	s.Timeout *= time.Second // scale the raw number into a duration
}

func main() {
	loader, err := config.NewLoader(context.Background(),
		env.New(env.WithDefaults(".env")),
		file.New(file.WithPath("config.json")),
	)
	if err != nil {
		log.Fatal(err)
	}

	store := config.NewStore[Settings](&Settings{})
	if err := config.Load(loader, store); err != nil {
		log.Fatal(err) // only structural errors (e.g. target is not a pointer to struct)
	}

	cfg, err := store.Config()
	// Per-load errors (missing required keys, decode failures) are surfaced
	// here, not returned by Load.
	fmt.Printf("%+v, err: %v\n", cfg, err)
}
```

## Holding the configuration

The loader loads into a `config.Store[T]` — a generic, concurrency-safe holder
for the configuration struct `T`. It is the only target `Load` accepts:

```go
func Load[T any](l *config.Loader, s *config.Store[T]) error
```

Build a store with `config.NewStore[T]` and pass it a `config.Handler[T]` that
supplies the type-specific parts:

```go
type Handler[T any] interface {
	Default() *T // fresh *T with defaults; called for every (re)load
	Set(*T)      // post-process the resolved snapshot (scale durations, derive fields)
}
```

On every load (including watcher-triggered reloads) the store hands the loader a
fresh `*T` from `Default()`, the loader resolves the sources into it, `Set()`
post-processes the result, and the value is stored. Read the current value back
with `store.Config()`, which is safe to call concurrently with reloads and
returns the last load's error alongside the config, so a bad reload never
silently replaces a good snapshot.

`NewStore` also accepts a `nil` handler, in which case a zero-valued `*T` is used
for every load and no post-processing runs:

```go
store := config.NewStore[Settings](nil)
```

A common pattern is to let the configuration struct be its own handler by
defining `Default` and `Set` on it (as in the quick start above), then passing a
zero value: `config.NewStore[Settings](&Settings{})`.

### Handler

`Default` and `Set` run inside the loader, so neither may call back into the
configuration:

- `Set` runs while the store holds its lock, so the store's `Config()` would
  wait for that lock and deadlock, already on the first `Load`.
- Both run while the loader holds its lock (`Default` on the reloads of
  `AddSource` and the watchers, `Set` on every load), so `config.Load`,
  `SubConfig.Load` and every `Loader` method (`AddSource`, `SetCrypto`) would
  deadlock the same way.

`Default` could call `Config()` without a deadlock, but it would only see the
previous snapshot.

Keep `Default` and `Set` to building and adjusting the value they get. Work
that needs the new configuration (reading it with `Config()`, restarting a
component with it) belongs to a goroutine of the application, which `Set` may
wake:

```go
type handler struct {
	changed chan struct{} // capacity 1: one pending wake-up is enough
}

func (h *handler) Default() *Settings { return &Settings{Port: 8080} }

func (h *handler) Set(*Settings) {
	select {
	case h.changed <- struct{}{}:
	default: // a wake-up is already pending
	}
}

h := &handler{changed: make(chan struct{}, 1)}
store := config.NewStore[Settings](h)
// config.Load(loader, store) ...

go func() {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.changed:
			// Outside the loader: Config waits until the store holds the new
			// snapshot, then returns it.
			cfg, err := store.Config()
			// apply cfg ...
		}
	}
}()
```

## The `config` tag

```
`config:"<key>[,required][,encrypted][,backend=<name>]"`
```

| Token           | Meaning                                                                 |
|-----------------|-------------------------------------------------------------------------|
| `<key>`         | Key looked up in the source data.                                       |
| `required`      | Load fails (via the snapshot error) if the key is not found. Below a nested struct, only when that struct is found (see below). |
| `encrypted`     | The value may be an `ENC(...)` encrypted string; see [Encrypted values](#encrypted-values). |
| `backend=<name>`| Only read this field from the source whose name matches `<name>`. May be repeated (`backend=a,backend=b`) to allow several sources. |
| `-` (as `<key>`)| For a struct field: inline its fields into the parent. Otherwise: skip. |

Nested `struct`, `*struct`, and `[]struct` fields are resolved recursively;
the key names the sub-document. A `*config.SubConfig` field keeps its
sub-document undecoded, see [Sub-configs](#sub-configs). Fields with an empty
key are ignored: a field with no tag, and a tag with options only
(`config:",required"`). The data under the empty key `""` is never loaded.

`required` below a nested `struct` or `*struct` is checked only when the
struct's own key is found. A struct missing from every source is no error
unless its field is tagged `required` itself: its required fields are not
reported, and a `*struct` keeps the value `Default()` gave it (`nil` by
default). A `[]struct` checks the required fields of every element.

A `struct` or `*struct` field whose type has no field with a key is a **leaf**,
decoded as one value like a string or a number: e.g. `time.Time`, a type with
its own `UnmarshalJSON`/`UnmarshalText`, or a struct made of untagged fields
only (decoded by its Go field names as JSON). A type with keyed fields is
resolved key by key. A type with both — keyed fields and an `UnmarshalJSON` or
`UnmarshalText` method (on it or on a pointer to it, its own or promoted from
an embedded field such as an untagged `time.Time`) — is a `Load` error, because
decoding it as one value would silently ignore its keys and their `required`,
`encrypted` and `backend=` options:

```go
type Settings struct {
	Since time.Time `config:"since"` // {"since": "2026-12-17T10:30:00Z"}
	Point Point     `config:"point"` // type Point struct{ X, Y int } — {"point": {"X": 1, "Y": 2}}
}
```

A type that contains itself through tagged fields (`Next *Node` with a key in
`Node`, or `[]Item` in `Item`) is not supported: `Load` returns an error and
does not register the store. A type may contain itself through a
`*config.SubConfig` field, which is loaded level by level on demand.

> **Note:** the option order matters — the key must come first
> (`"key,required"`, not `"required,key"`).

## Sub-configs

Sometimes the *shape* of a configuration block is not known when the
configuration struct is written: the same block means one thing for one app and
something entirely different for another. Type such a field
`*config.SubConfig` — the loader then captures the sub-document instead of
decoding it, and the application decides at runtime what to load it into:

```go
type Amd2Config struct {
	Active    bool              `config:"active"`
	AppParams *config.SubConfig `config:"app-params"`
}

type Amd2AppParams struct {
	Record   int    `config:"record"`
	Filepath string `config:"filepath"`
}

type Amd2AppParamsSecond struct {
	Mode   string `config:"mode"`
	APIKey string `config:"api-key,encrypted"`
}
```

```go
// Values the target already holds are its defaults: only keys present in the
// sources overwrite them.
params := &Amd2AppParams{Record: 1}
if err := cfg.Amd2Config.AppParams.Load(params); err != nil { ... }

// The very same sub-document, loaded into an unrelated struct:
second := &Amd2AppParamsSecond{}
if err := cfg.Amd2Config.AppParams.Load(second); err != nil { ... }
```

`Load` resolves the target exactly like a nested struct field is resolved, so
everything above keeps working inside a sub-config: `config` tags, nested
structs and lists, `required`, `encrypted` (the loader's crypto decrypts
`ENC(...)` values in the target too), per-field source precedence and merging
across sources. A `backend=` pin on the `SubConfig` field locks the target's
fields to the same sources, just as it does for a nested struct. Every encoder
(JSON, YAML, TOML) and backend is supported, and the values of the sub-document
decode by the same rules as every other value (see [Value decoding](#value-decoding)).

Two more rules:

- If the key is in none of the sources, the field stays `nil` and `Load` is a
  no-op that leaves the target untouched (a `nil` `*SubConfig` is safe to call).
  Tag the field `required` to turn a missing block into a load error.
- A `SubConfig` belongs to the snapshot it was loaded into. After a
  watcher-triggered reload take it from a fresh `store.Config()` and call `Load`
  again to see the new values.

## Encrypted values

Sensitive fields (passwords, API keys) can be stored encrypted in the config
source. Mark the field with the `encrypted` tag option and store the value in
the `ENC(<kid>:<base64>)` envelope, where `<kid>` names the key it was
encrypted with:

```go
type Settings struct {
	DBPass string `config:"db_pass,encrypted"`
}
```

```json
{ "db_pass": "ENC(prod-2026-07:4Yw3...base64...)" }
```

Keys live in a **key-ring file**: one `<kid>: <base64 32-byte key>` entry per
line, blank lines and `#` comments allowed, the **first entry is the active
key** (used for encryption; the others only decrypt):

```
# config.keyring
prod-2026-07: 4Yw3...base64...   # active
prod-2026-01: 9k2f...base64...
```

Configure a `crypto.Crypto` on the loader before calling `Load`. It wraps the
key ring and the ENC(...) envelope handling, hiding the cipher implementation
from the loader. `crypto.New` loads a key ring file and turns each raw key
into a `crypto.Decrypter` with the key parser you supply — the cipher is
pluggable, the `crypto/aesgcm` subpackage ships AES-256-GCM, but anything
implementing `crypto.Decrypter` (Vault, KMS, ...) can be a key:

```go
import (
	"github.com/Ak-Army/config/crypto"
	"github.com/Ak-Army/config/crypto/aesgcm"
)

cr, err := crypto.New("config.keyring", func(key []byte) (crypto.Decrypter, error) {
	return aesgcm.New(key)
})
if err != nil { ... }
loader.SetCrypto(cr)
```

Call it before `Load`: `SetCrypto` does not reload the stores already loaded,
so a store loaded before it keeps its snapshot, with the errors of its
encrypted fields, until the next reload.

Rules:

- `encrypted` applies only to leaf `string` / `*string` fields (including
  named string types); on other field types the load reports an error, on
  struct/list fields the option is ignored.
- A tagged field whose value is **not** in `ENC(...)` form passes through as
  plaintext — the same field can be encrypted in production and plain in a
  local config. The one exception is a value still wrapped in the
  `PLAIN(...)` marker: that is an unfinished encryption and is reported as a
  field error, see
  [Encrypting an existing config](#encrypting-an-existing-config).
- An `ENC(...)` value without a configured crypto, with an unknown key id, or
  one that fails to decrypt, surfaces as a per-field error via
  `store.Config()`.
- The feature is encoder- and backend-agnostic: it works with JSON, YAML and
  TOML files, env and Consul sources alike.

### Producing encrypted values

Use the `configcrypt` helper (alias it as
`go run github.com/Ak-Army/config/cmd/configcrypt`). It takes a command
(`create`, `update`, `encrypt`, `decrypt`), and every command needs the keyring
with `-key`:

```sh
# create a keyring holding one fresh 32-byte key
# (-kid defaults to kid-<YYYYMMDD> and takes letters, digits, '.', '_' and '-';
# the keyring is written with mode 0600; an existing keyring is kept and the
# command fails, unless -force overwrites it and every key it holds)
configcrypt create -key config.keyring -kid prod-2026-07

# encrypt a value with the active key: -in - reads it from stdin (one trailing
# "\n" or "\r\n" is dropped), which keeps it out of the process list and the
# shell history; -in "<value>" works too, but warns on stderr
printf %s "$SECRET" | configcrypt encrypt -key config.keyring -in -
# -> ENC(prod-2026-07:4Yw3...base64...)

# decrypt / inspect a value
configcrypt decrypt -key config.keyring -in 'ENC(prod-2026-07:4Yw3...)'

# print a whole config with every ENC(...) value decrypted
configcrypt decrypt -key config.keyring -file config.json
# or turn every ENC(...) value of it back into a PLAIN(...) marker in place
configcrypt decrypt -key config.keyring -file config.json -write
```

`decrypt -write` leaves the file in the state
[Encrypting an existing config](#encrypting-an-existing-config) starts from, so
`encrypt -file` encrypts it again. The file then holds plaintext secrets: it is
written with mode 0600 (through a symlink, the file the link points to).
`-write` checks the markers it writes with the rule `encrypt -file` applies
(see below), so a value whose marker would be ambiguous — its plaintext holds
`\`, `"`, `'`, `)`, `PLAIN(`, `ENC(` or a line break, or the text after it on its line
holds a `)` or does not start with a character closing the value — fails the
run with its line and key id, and the file stays untouched.

Programmatic encryption is available via `crypto.EncryptValue`.

### Encrypting an existing config

To switch the plaintext values of a config over, mark each of them with the
`PLAIN(...)` marker:

```json
{
  "db_pass": "PLAIN(hunter2)",
  "api-key": "PLAIN(s3cr3t)"
}
```

then encrypt the whole file in one go:

```sh
configcrypt encrypt -key config.keyring -file config.json
# encrypted 2, re-keyed 0, unchanged 0
```

Every marker is replaced by an envelope built with the active key, and the file
is rewritten in place (atomically) — the marked values are the only thing that
changes, formatting, key order and comments stay byte for byte the same. The
replacement is textual, so it works for JSON, YAML and TOML alike, and the same
run also re-keys the values that were already encrypted (see
[Key rotation](#key-rotation)), which makes re-running it a no-op.

The replacement encrypts the characters between `PLAIN(` and the first `)`
that a character closing the config value follows (a quote, `,`, `}`, `]`,
whitespace or the line end) as they stand in the file, not the value your
parser would read. So a marker is **ambiguous**, and `encrypt -file` refuses
the whole file naming its line (never its value), when it is not closed so on
its own line, when its value holds `\`, `"`, `'`, `)`, `PLAIN(` or `ENC(`, or when
another `)` follows it on its line before the next `PLAIN(` marker (the `)` of
an `ENC(...)` value does not count). Every `PLAIN(` of the file, a comment
included, must start such a marker. Encrypt such a value with `encrypt -in -`
and paste the envelope in, as well as a value spanning multiple lines, which
cannot be marked at all. A minified document may hold several markers on one
line, also next to `ENC(...)` values. An `ENC(...)` envelope never spans lines
or whitespace: an `ENC(` left open, say in a comment, is not an envelope and
stays as it is.

> **Careful:** the marker is a transient state. A `PLAIN(...)` value left in a
> config is **not** loaded: the field reports an error via `store.Config()`, so
> a forgotten encryption surfaces at startup instead of silently loading the
> marker as the value.

### Key rotation

Every value names its key, so old and new keys can coexist while configs are
re-encrypted:

1. Add a new key to the keyring:

   ```sh
   configcrypt update -key config.keyring -kid prod-2026-07
   ```

   `update` **appends** the key (and says so on stderr), so move its line to the
   **top** of the file to make it the active one, keeping the old entry below it
   (it is still needed to decrypt the not yet re-encrypted values). A kid the
   keyring already holds, or one it could not load, is refused and the keyring
   stays untouched: pass another `-kid`. The keyring is replaced atomically and
   keeps its permission bits, but the new file belongs to the user running
   `update`: run it as the keyring's owner, or `chown` it back.
2. Deploy the keyring — services now decrypt both old and new values.
3. Re-encrypt each config with the active key; only `ENC(...)` values change,
   every other byte of the file stays untouched (works for JSON, YAML, TOML):

   ```sh
   configcrypt encrypt -key config.keyring -file config.json
   ```

   The file is rewritten in place (atomically); values already encrypted with
   the active key are left alone, so re-running it is a no-op. The same run
   also picks up any `PLAIN(...)` marker, see
   [Encrypting an existing config](#encrypting-an-existing-config).
4. Once no config references the old key id (`grep -r 'ENC(prod-2026-01:'`),
   remove its line from the keyring.

### What the encryption protects

- The keyring is the secret: keep it at mode 0600, readable only by the user
  the service runs as. `create` writes it so and `update` keeps its permission
  bits, but nothing checks them when the keyring is loaded.
- An envelope is bound to its key, not to its field: no associated data ties
  it to the field it was made for, so whoever can write the config source — a
  file, or the keys of a Consul prefix — can copy an `ENC(...)` value from one
  field into another, and the service decrypts it there. Treat write access to
  the config source, Consul KV write rights included, as the trust boundary.

## Sources (backends)

| Backend  | Constructor        | Notable options                                             |
|----------|--------------------|-------------------------------------------------------------|
| File     | `file.New(...)`    | `WithPath`, `WithWatchInterval`, `WithOption(backend...)`   |
| Env      | `env.New(...)`     | `WithDefaults` (dotenv file), `WithPrefix`, `WithStripPrefix`, `WithWatchInterval` |
| Consul   | `consul.New(...)`  | `WithClient` (required), `WithPrefix`, `WithStripPrefix`     |
| Memory   | `memory.New(...)`  | `WithValue` (a Go value), `WithDocument` (bytes in the encoder's format); for tests |

Common backend options (via `WithOption`): `backend.WithName(...)` sets the
name matched by `backend=`, `backend.WithEncoder(...)` picks the encoder,
`backend.WithWatcher()` enables watching.

### Consul prefix

End the Consul prefix with `/` (`consul.WithPrefix("cfg/")`): Consul matches it
as a plain string prefix, so `cfg` would also read the keys of `cfg2/`.
`Read` gives up after 10 seconds, or as soon as the backend's context
(`backend.WithContext`) is cancelled.

If every key under the prefix is deleted, a running watcher delivers an update
with no keys, while `Read` (at the next start) fails with `source not found`.

### Unusable Consul values

The Consul source reads its prefix **key by key**: a value that does not decode
in the source's encoder (a YAML or TOML NaN or infinite number counts as such,
JSON cannot represent it), or whose path clashes with another key (`a` and `a/b`),
drops only that key, never the whole read or watch update. The key falls back
to its **last usable value** seen by this process; a key that never had one is
left out. A deleted key is forgotten, last usable value included, and so is a
key with an empty value: clearing a key switches it off instead of reviving
its last usable value. Which YAML and TOML values are unusable (null or
colliding mapping keys, NaN) is described under [Encoders](#encoders).

Each unusable key is logged once per Consul `ModifyIndex` as a warning
(`Unable to use Consul value`, fields `key`, `modifyIndex`, `lastValidKept`)
through the logger in the backend's context (`backend.WithContext`).
Folder keys (ending in `/`) are skipped silently.

### Source precedence

Resolution is **per field**: each field independently takes its value from the
**first registered source that has the key** (deterministic, in registration
order). Because of this, a nested `struct` can be assembled from several sources
at once — each of its fields is filled from whichever source provides it.

Pin a field to one or more sources with `backend=<name>` (repeat the option to
allow several); the field is then read only from those, still in registration
order. A pin on a nested `struct` or `[]struct` **locks all of its subfields**
to the same sources — a subfield's own `backend=` cannot widen or change it.

## Encoders

`encoder/json` (default), `encoder/yaml`, `encoder/toml`. Set per source:

```go
file.New(file.WithPath("config.yaml"),
	file.WithOption(backend.WithEncoder(yaml.New())))
```

YAML mapping keys that are not strings (`codes: {404: x}`) load as their
string form (`"404"`), so such a mapping fits a `map[string]string` field. A
null key (`~: a`), two keys of one mapping that become the same string (`1` and
`1.0`), and a NaN or infinite number (YAML `.nan`, TOML `nan`), which JSON
cannot represent, make the document unusable, with an error that names the key
path but not the value: a file holding one fails to load, a Consul value holding
one is dropped (see [Unusable Consul values](#unusable-consul-values)).

> **Changed in v1.4.0:** the `encoder.Encoder` interface is narrower: `Decode`
> and `DecodeDataList` are gone, and `DecodeData` and `DecodeValue` take the
> document as `[]byte` instead of `any`. An encoder only parses the documents
> of its format; the loader decodes the values (see below). A custom encoder
> drops the two methods and takes `[]byte`; code that decoded a value of
> `backend.Content.Data` with `Content.Encoder.Decode` asserts it to
> `json.RawMessage` and unmarshals it with `encoding/json`.
>
> YAML files now follow the key rules above, as Consul values already did. A
> non-string key nested in a mapping used to fail the whole file; it now loads
> as its string form. A top-level one used to load under its source text
> (`0x1F`, `1.0`, `2024-01-01`); it now loads as its string form (`31`, `1`,
> `2024-01-01 00:00:00 +0000 UTC`). A top-level null key, dropped silently
> before, and two top-level keys that become the same string (`1` and `1.0`)
> now fail the file.

### Value decoding

The encoder only parses a source: every source hands the loader its values as
JSON, and the loader decodes each value the same way, whatever the encoder and
the backend. The rules below go by kind: they apply to a field of a string,
bool, integer or float kind, named types included (`time.Duration`,
`type Port int`, `type Mode string`), to a pointer to one, and to the elements
of a slice or map of one. A type with its own `UnmarshalJSON` or
`UnmarshalText` is the exception: it decodes the value itself.

- a string holding a number into a number field (`"8080"` → `8080`, `""` →
  `0`); a fraction into an integer field is truncated towards zero (`"20.7"` →
  `20`); `true` and `false` into a number field as `1` and `0`;
- a number into a string field (`42` → `"42"`, but see the warning below);
- a string into a bool field as `strconv.ParseBool` reads it (`1`, `t`, `T`,
  `TRUE`, `true`, `True`, `0`, `f`, `F`, `FALSE`, `false`, `False`), `""` as
  `false`; a number is not a bool;
- white space around a number or bool text is trimmed (`"8080\n"`, as read
  from a secret file);
- `null` into such a field as its zero value (`nil` for a pointer);
- an empty array `[]` into a struct or map field as an empty one.

So an environment variable, always a string, loads into an `int` or `bool`
field (`DEBUG=true`, `DEBUG=1`), and a YAML or TOML file may quote its numbers
(`port: "8080"`, `ids: [1, "2"]`). A text these rules do not read is a decode
error, such as `"12abc"` or `"1e3"` into an integer field, or a non-empty array
into a struct or map field. A `time.Duration` is an integer of nanoseconds:
`"1500"` loads as `1.5µs`, `1.9` as `1ns`, and `"30s"` is an error. These rules
belong to the loader: the `jsoniter` configs of the application keep their own
behaviour.

> **Warning:** YAML and TOML parse a number before the loader sees it, so a
> string field receives the number re-encoded, not the text as written: YAML
> `1.10` loads as `"1.1"`, YAML `0123` (an octal number) as `"83"`, and TOML
> `0o123` as `"83"`. Quote such values (versions, zip codes, numbers with
> leading zeros) in YAML and TOML. JSON keeps the text of a number: `1.10`
> loads as `"1.10"`.

> **Changed in v1.4.0:** `encoder/json` used to register jsoniter's `extra`
> fuzzy decoders globally, for every jsoniter config of the application, and
> decoded the values of JSON sources with them, while YAML and TOML values
> decoded strictly. Now the values of every encoder decode through the one path
> above, and nothing is registered globally: an application whose own
> `jsoniter` calls rely on fuzzy decoding has to call
> `extra.RegisterFuzzyDecoders()` itself. The rules are stricter than `extra`
> was: `"12abc"` (or `"30s"`) and `"1e3"` loaded into an integer field as `12`
> (`30`) and `1`, and a non-empty array into a struct or map field as an empty
> one; these are decode errors now. A string loads into a bool field (which
> `extra` did not support), YAML and TOML values decode leniently too, and white
> space around a number or bool text is trimmed.

## Watching / hot-reload

Enable with `backend.WithWatcher()`. When a watched source changes, every store
previously passed to `Load` is re-populated and its next `Config()` returns the
new snapshot. Watching stops when the `context.Context` given to `NewLoader`
is cancelled.

That context owns the goroutines that watch the sources (one per watched
source, `AddSource` included). Cancelling it is the only way to stop them, the
loader has no `Close`, and it does not wait for them to exit: each one stops
its watcher when it sees the cancellation. A store passed to `Load` stays
registered for reloads as long as the loader lives; it cannot be unregistered.

## Error handling

There are two error channels:

- `Load` (and `NewLoader`/`AddSource`) return **structural** errors — a bad
  target type (not a pointer to struct, a recursive type, or a field type that
  both decodes itself and has keys), or a source that fails its initial read
  or the creation of its watcher.
- **Per-field** errors (missing required keys, decode failures) are surfaced via
  `store.Config()`'s second return value, so a bad reload never replaces a good
  snapshot silently.

A per-field error does not stop the load: every other field (list elements and
the fields after them included) is still resolved, and all errors of the load
are returned together, joined with `errors.Join` — one error per line, the
missing required keys outside lists first. `errors.Is` and `errors.As` reach
each of them, as they reach the source errors `AddSource` returns.

A source starts in two steps: every source is read and its watcher created
first, and only then are the sources registered and watched. So a failing
`NewLoader` leaves nothing running: it stops the watchers it has created and
returns the error of the failing source, without a loader. To retry, build new
backend instances rather than passing the same ones again, as a backend may
keep state from its reads: the env backend lets the real environment win over
its defaults file only on its first `Read`, a reused instance lets the file
win. `AddSource` registers and watches the sources that start, leaves out the
failing ones, and returns their errors.

> **Changed in v1.4.0:** a load used to report only the first missing required
> key and drop the decode failures then (inside a list it also left the later
> elements and the fields after the list unresolved), a required field below a
> missing optional struct
> failed the load, and decode failures came as one string prefixed with
> `data loading errors:`. Code that matches the error text has to follow the
> new format.
