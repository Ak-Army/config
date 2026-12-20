package config

import (
	"context"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/Ak-Army/config/backend"
	"github.com/Ak-Army/config/crypto"
	"github.com/Ak-Army/config/encoder"
)

type Loader struct {
	mu             sync.Mutex
	ctx            context.Context
	backend        []backend.Backend
	backendWatcher []loadable
	maps           map[backend.Backend]*backend.Content
	// structCache holds the parsed, instance-independent description of a
	// snapshot type. It lets reloads (e.g. triggered by watchers) skip the
	// tag parsing done by parseType and only rebind the reflect values.
	structCache map[specKey][]*fieldSpec
	crypto      *crypto.Crypto
}

// specKey identifies a cached spec tree. The same struct type yields different
// specs depending on the restrictions it is parsed under — a SubConfig target
// inherits the pin and the list-element lock of the field it was captured from
// — so both are part of the key.
type specKey struct {
	t      reflect.Type
	pin    string
	locked bool
}

// fieldSpec is the cached, instance-independent description of one struct
// field. It is derived from the struct type once (parseType) and reused for
// every load, where bind turns it into a value-bound field.
type fieldSpec struct {
	index     int
	name      string
	key       string
	required  bool
	encrypted bool
	isList    bool
	// locked records whether the field sits in a []struct element subtree. Only
	// a SubConfig field needs it, to parse its deferred target under the same
	// restriction the element subtree was parsed with.
	locked   bool
	sources  []string
	handling handling
	subSpecs []*fieldSpec
}

const (
	// tagName is the struct tag the loader reads.
	tagName = "config"
	// flattenTag promotes the children of a struct field to the parent level.
	flattenTag = "-"
)

// The interfaces that make a struct decode itself from one value. A struct
// field type with config keys must not implement them (see parseNested).
var (
	jsonUnmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// handling describes how a field is bound and resolved.
type handling int

const (
	handleScalar        handling = iota // leaf value
	handleStruct                        // nested struct (by value)
	handlePtrStruct                     // nested *struct
	handleListStruct                    // []struct
	handleFlattenStruct                 // tag == "-" struct: children promoted
	handleFlattenPtr                    // tag == "-" *struct: children promoted
	handleSubConfig                     // SubConfig / *SubConfig: sub-document captured, decoded later
)

type field struct {
	name      string
	key       string
	spec      *fieldSpec
	value     reflect.Value
	origValue reflect.Value
	required  bool
	encrypted bool
	isList    bool
	sources   []string
	subFields []*field
	found     bool
}

// openedSource is a source past the first phase of its start: read once, its
// watcher created but not watching yet.
type openedSource struct {
	backend backend.Backend
	content *backend.Content
	watcher backend.Watcher // nil: the source is not watched
}

// NewLoader reads every source and starts watching the ones with a watcher,
// until ctx is cancelled. If a source fails, it stops the watchers created so
// far and returns the error of that source: no loader is left running.
func NewLoader(ctx context.Context, sources ...backend.Backend) (*Loader, error) {
	l := &Loader{
		ctx:         ctx,
		maps:        make(map[backend.Backend]*backend.Content),
		structCache: make(map[specKey][]*fieldSpec),
	}
	opened := make([]openedSource, 0, len(sources))
	for _, s := range sources {
		o, err := openSource(s)
		if err != nil {
			stopWatchers(opened)
			return nil, err
		}
		opened = append(opened, o)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.register(opened)
	return l, nil
}

// SetCrypto sets the crypto used to decode ENC(...) values of fields tagged
// with the `encrypted` option. Call it before Load.
func (l *Loader) SetCrypto(c *crypto.Crypto) {
	l.mu.Lock()
	l.crypto = c
	l.mu.Unlock()
}

// AddSource adds the sources after the registered ones, started like NewLoader
// starts them, then reloads every registered store. A failing source is left
// out; the others are added, and the errors of the failing ones are returned,
// joined.
func (l *Loader) AddSource(sources ...backend.Backend) error {
	var gerr []error
	opened := make([]openedSource, 0, len(sources))
	for _, s := range sources {
		o, err := openSource(s)
		if err != nil {
			gerr = append(gerr, err)
			continue
		}
		opened = append(opened, o)
	}
	if len(opened) > 0 {
		l.mu.Lock()
		l.register(opened)
		// Re-resolve the already-registered stores so the new source's values
		// take effect immediately, rather than only after an unrelated watcher
		// event.
		for _, c := range l.backendWatcher {
			l.load(c)
		}
		l.mu.Unlock()
	}
	if len(gerr) > 0 {
		return fmt.Errorf("source loading errors: %w", errors.Join(gerr...))
	}
	return nil
}

// Load resolves the registered sources into a fresh snapshot produced by the
// store and stores the populated result. The store is also registered for
// watcher-triggered reloads.
//
// Load returns only structural errors: a store whose snapshot is not a pointer
// to struct, or a snapshot type the loader cannot describe (a recursive one, or
// one with a field type that both decodes itself and has config keys). The
// store is then not registered. Per-load errors (every missing required key and
// decode failure of the load, joined) are delivered to the store and surfaced
// via Store.Config, so a bad reload never silently replaces a good snapshot.
func Load[T any](l *Loader, s *Store[T]) error {
	to := s.newSnapshot()
	ref := reflect.ValueOf(to)

	if !ref.IsValid() || ref.Kind() != reflect.Pointer || ref.Elem().Kind() != reflect.Struct {
		return errors.New("provided target must be a pointer to struct")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// Parse before registering, so a rejected type never stays registered for
	// reloads. The parse is cached, so loadInto below reuses it.
	if _, err := l.specsFor(ref.Elem().Type(), parseScope{}); err != nil {
		return err
	}
	registered := slices.Contains(l.backendWatcher, loadable(s))
	if !registered {
		l.backendWatcher = append(l.backendWatcher, s)
	}
	l.loadInto(s, to)
	return nil
}

// load builds a fresh snapshot and stores it. It must be called with l.mu held.
func (l *Loader) load(c loadable) {
	l.loadInto(c, c.newSnapshot())
}

// loadInto resolves the sources into the given snapshot and stores it.
// It must be called with l.mu held.
func (l *Loader) loadInto(c loadable, to any) {
	ref := reflect.ValueOf(to).Elem()
	specs, err := l.specsFor(ref.Type(), parseScope{})
	if err != nil {
		c.setSnapshot(to, err)
		return
	}
	c.setSnapshot(to, l.resolve(bind(specs, ref)))
}

// specsFor returns the cached field description for t parsed under the given
// scope, parsing it on the first use. A snapshot type is parsed with the empty
// scope (no pin, unlocked); a SubConfig target inherits both from the field the
// sub-document was captured from. A type that cannot be parsed is not cached.
// It must be called with l.mu held.
func (l *Loader) specsFor(t reflect.Type, scope parseScope) ([]*fieldSpec, error) {
	key := specKey{t: t, pin: strings.Join(scope.sources, ","), locked: scope.locked}
	if specs, ok := l.structCache[key]; ok {
		return specs, nil
	}
	scope.visiting = make(map[reflect.Type]bool)
	specs, err := parseType(t, scope)
	if err != nil {
		return nil, err
	}
	l.structCache[key] = specs
	return specs, nil
}

// openSource is the first phase of starting a source: its first read and the
// creation of its watcher. It starts nothing, so a source that is never
// registered only needs its watcher stopped (see stopWatchers).
func openSource(s backend.Backend) (openedSource, error) {
	c, err := s.Read()
	if err != nil {
		return openedSource{}, err
	}
	w, err := s.Watcher()
	if err != nil {
		return openedSource{}, err
	}
	return openedSource{backend: s, content: c, watcher: w}, nil
}

// stopWatchers stops the watchers of opened sources that are not registered.
func stopWatchers(opened []openedSource) {
	for _, o := range opened {
		if o.watcher != nil {
			o.watcher.Stop()
		}
	}
}

// register is the second phase of starting sources: it adds them to the
// resolution order with their first content and starts watching the ones with
// a watcher. It must be called with l.mu held.
func (l *Loader) register(opened []openedSource) {
	for _, o := range opened {
		l.backend = append(l.backend, o.backend)
		l.maps[o.backend] = o.content
		if o.watcher != nil {
			ch := o.watcher.Watch()
			go l.watch(o.backend, o.watcher, ch)
		}
	}
}

// watch reloads every registered store with each content w delivers on ch for
// s. The loader's context owns it: on cancellation it stops w and returns.
func (l *Loader) watch(s backend.Backend, w backend.Watcher, ch <-chan *backend.Content) {
	for {
		select {
		case <-l.ctx.Done():
			w.Stop()
			return
		case content := <-ch:
			l.mu.Lock()
			l.maps[s] = content
			for _, config := range l.backendWatcher {
				l.load(config)
			}
			l.mu.Unlock()
		}
	}
}

// parseScope is what the enclosing fields impose on the fields parsed below
// them. It is passed down the recursion by value.
//
// sources is the effective `backend=` restriction imposed by an enclosing
// pinned struct/list, folded into every spec: parseTagSpec only applies a
// field's own pin when sources is still empty. This guarantees the invariant
// "a subfield cannot override an ancestor's pin" at spec-assembly time — each
// spec.sources already holds its final, effective backends, so resolve/bind
// never have to reconcile ancestor pins again.
//
// locked marks the element subtree of a []struct. A list is taken whole from
// one backend chosen at runtime (its elements cannot be merged across
// backends), so an element subfield's own `backend=` pin is meaningless — the
// data only exists in the list's backend. parseTagSpec therefore drops own pins
// while locked, leaving sources empty so the field reads from the single
// list-supplied candidate instead of resolving to zero.
//
// visiting holds the struct types on the current recursion path, not every
// type seen, so two sibling fields may share a type. Descending into a type on
// the path again would never end, so parseChildren rejects it. A SubConfig
// field does not descend, so a type may contain itself through one.
type parseScope struct {
	sources  []string
	locked   bool
	visiting map[reflect.Type]bool
}

// below returns the scope of the fields nested under spec: they inherit its
// effective sources.
func (sc parseScope) below(spec *fieldSpec) parseScope {
	sc.sources = spec.sources
	return sc
}

// parseType derives the instance-independent field description for a struct
// type. The result depends only on the type (field names, tags, kinds), so it
// is cached and reused across loads; bind turns it into value-bound fields.
func parseType(t reflect.Type, scope parseScope) ([]*fieldSpec, error) {
	scope.visiting[t] = true
	defer delete(scope.visiting, t)
	var list []*fieldSpec
	for i := range t.NumField() {
		structField := t.Field(i)
		if skipField(structField) {
			continue
		}
		spec := &fieldSpec{index: i, name: structField.Name, sources: scope.sources}
		if err := spec.parseField(structField, scope); err != nil {
			return nil, err
		}
		list = append(list, spec)
	}
	return list, nil
}

// skipField reports whether the loader leaves a struct field alone: an
// unexported field, a field with an empty key (untagged, or a tag such as
// `config:",required"`) and a `-` field with no struct to flatten.
func skipField(sf reflect.StructField) bool {
	if !sf.IsExported() {
		return true
	}
	tag := sf.Tag.Get(tagName)
	if tag == flattenTag {
		return !canFlatten(sf.Type)
	}
	key, _, _ := strings.Cut(tag, ",")
	return key == ""
}

// canFlatten reports whether a `-` field of type t has children to promote to
// the parent level: t is a struct or *struct other than a SubConfig.
func canFlatten(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct && t != subConfigType
}

// parseField fills in how the field is handled, by its tag and kind: a `-`
// flatten, a struct, a list, a pointer or, by default, a leaf (handleScalar).
func (s *fieldSpec) parseField(sf reflect.StructField, scope parseScope) error {
	tag := sf.Tag.Get(tagName)
	if tag == flattenTag {
		return s.parseFlatten(sf.Type, scope)
	}
	s.parseTagSpec(tag, scope)
	switch sf.Type.Kind() {
	case reflect.Struct:
		return s.parseStruct(sf.Type, scope)
	case reflect.Slice:
		return s.parseList(sf.Type, scope)
	case reflect.Pointer:
		return s.parsePointer(sf.Type, scope)
	}
	return nil
}

// parseFlatten handles a `-` struct or *struct field (skipField drops every
// other `-` field): its children are promoted to the parent level, parsed
// under the parent's scope.
func (s *fieldSpec) parseFlatten(typ reflect.Type, scope parseScope) error {
	s.handling = handleFlattenStruct
	if typ.Kind() == reflect.Pointer {
		s.handling = handleFlattenPtr
		typ = typ.Elem()
	}
	return s.parseChildren(typ, scope)
}

// parseStruct handles a struct field: a SubConfig or a nested struct.
func (s *fieldSpec) parseStruct(typ reflect.Type, scope parseScope) error {
	if typ == subConfigType {
		s.markSubConfig(scope)
		return nil
	}
	return s.parseNested(typ, handleStruct, scope)
}

// parsePointer handles a pointer field: a *SubConfig, a nested *struct, or a
// leaf for any other element type.
func (s *fieldSpec) parsePointer(typ reflect.Type, scope parseScope) error {
	elem := typ.Elem()
	switch {
	case elem == subConfigType:
		s.markSubConfig(scope)
	case elem.Kind() == reflect.Struct:
		return s.parseNested(elem, handlePtrStruct, scope)
	}
	return nil
}

// parseList handles a slice field. A []struct gets a locked element subtree:
// it is atomic to the backend that supplies the list at runtime, so own pins
// are dropped there. Any other slice is a leaf.
func (s *fieldSpec) parseList(typ reflect.Type, scope parseScope) error {
	if typ.Elem().Kind() != reflect.Struct {
		return nil
	}
	s.handling = handleListStruct
	s.isList = true
	elemScope := scope.below(s)
	elemScope.locked = true
	return s.parseChildren(typ.Elem(), elemScope)
}

// parseNested makes a nested struct (or *struct) field with keyed fields
// resolve key by key with the given handling. A type with no keyed field (e.g.
// time.Time, or one with its own UnmarshalJSON) is a leaf, decoded as one value
// like any other leaf. A type that decodes itself (json.Unmarshaler or
// encoding.TextUnmarshaler, its own method or one promoted from an embedded
// field) and has keyed fields is rejected: decoding it as one value would
// silently ignore its keys and their options.
func (s *fieldSpec) parseNested(typ reflect.Type, nested handling, scope parseScope) error {
	if err := s.parseChildren(typ, scope.below(s)); err != nil {
		return err
	}
	keyed := hasKeyedField(s.subSpecs)
	switch {
	case keyed && decodesItself(typ):
		return fmt.Errorf("type %s at field %s decodes itself (UnmarshalJSON or UnmarshalText) and has config keys; "+
			"drop one of them", typ, s.name)
	case keyed:
		s.handling = nested
	default:
		s.subSpecs = nil
	}
	return nil
}

// parseChildren parses the struct type the field descends into. A type
// already on the current recursion path would recurse forever, at parse time
// and at every load, so it is rejected.
func (s *fieldSpec) parseChildren(typ reflect.Type, scope parseScope) error {
	if scope.visiting[typ] {
		return fmt.Errorf("recursive type %s at field %s is not supported", typ, s.name)
	}
	specs, err := parseType(typ, scope)
	if err != nil {
		return err
	}
	s.subSpecs = specs
	return nil
}

// decodesItself reports whether a value of struct type t decodes itself: *t
// implements json.Unmarshaler or encoding.TextUnmarshaler (the method set of
// *t includes the value-receiver methods of t).
func decodesItself(t reflect.Type) bool {
	ptr := reflect.PointerTo(t)
	return ptr.Implements(jsonUnmarshalerType) || ptr.Implements(textUnmarshalerType)
}

// hasKeyedField reports whether specs bind at least one keyed field, looking
// through `-` flattened structs, whose children bind at the same level.
func hasKeyedField(specs []*fieldSpec) bool {
	for _, spec := range specs {
		if !spec.isFlatten() || hasKeyedField(spec.subSpecs) {
			return true
		}
	}
	return false
}

// isFlatten reports whether the spec is a `-` struct whose children are
// promoted to the parent level.
func (s *fieldSpec) isFlatten() bool {
	return s.handling == handleFlattenStruct || s.handling == handleFlattenPtr
}

// bind turns cached field specs into value-bound fields for the given struct
// value. It performs the same reflect wiring parseType could not (values differ
// per snapshot) but skips the tag parsing already done by parseType.
//
// The fields bound at one level share a single backing array (one allocation
// instead of one per field), and leaf/list fields alias their value onto the
// target field instead of allocating a scratch copy, so a scratch value is only
// materialised where the resolve step genuinely accumulates into it (nested and
// pointer structs).
func bind(specs []*fieldSpec, ref reflect.Value) []*field {
	direct := 0
	for _, spec := range specs {
		if !spec.isFlatten() {
			direct++
		}
	}
	backing := make([]field, direct)
	list := make([]*field, 0, len(specs))
	bi := 0
	for _, spec := range specs {
		originalValue := ref.Field(spec.index)
		switch spec.handling {
		case handleFlattenStruct:
			// Bind the promoted children directly to the real field so their
			// decoded values land in the snapshot instead of a scratch copy.
			list = append(list, bind(spec.subSpecs, originalValue)...)
			continue
		case handleFlattenPtr:
			if originalValue.IsNil() {
				originalValue.Set(reflect.New(originalValue.Type().Elem()))
			}
			list = append(list, bind(spec.subSpecs, originalValue.Elem())...)
			continue
		}
		f := &backing[bi]
		bi++
		f.name = spec.name
		f.key = spec.key
		f.spec = spec
		f.origValue = originalValue
		f.required = spec.required
		f.encrypted = spec.encrypted
		f.isList = spec.isList
		f.sources = spec.sources
		switch spec.handling {
		case handleStruct:
			value := reflect.New(originalValue.Type()).Elem()
			value.Set(originalValue)
			f.value = value
			f.subFields = bind(spec.subSpecs, value)
		case handlePtrStruct:
			// Copy the pointer onto a scratch, allocating the pointee there
			// when nil, so every subfield aliases f.value.Elem() and the real
			// field is only replaced by resolve's found write-back.
			value := reflect.New(originalValue.Type()).Elem()
			value.Set(originalValue)
			if value.IsNil() {
				value.Set(reflect.New(originalValue.Type().Elem()))
			}
			f.value = value
			f.subFields = bind(spec.subSpecs, value.Elem())
		case handleListStruct:
			// No template bind: resolveListField re-binds each element from
			// spec.subSpecs, so a throwaway template here would only waste an
			// allocation per load. f.isList alone flags the list to resolveField.
			f.value = originalValue
		default: // handleScalar: decode straight into the target field.
			f.value = originalValue
		}
		list = append(list, f)
	}
	return list
}

// markSubConfig turns the spec into a deferred sub-document field. The parser
// stops here: a SubConfig holds a whole document whose shape is only known when
// the application loads it into a target, so there are no subSpecs to derive.
func (s *fieldSpec) markSubConfig(scope parseScope) {
	s.handling = handleSubConfig
	s.locked = scope.locked
}

// parseTagSpec reads the key and the options of the field's `config` tag.
func (s *fieldSpec) parseTagSpec(tag string, scope parseScope) {
	isEmpty := len(s.sources) == 0
	key, opts, _ := strings.Cut(tag, ",")
	s.key = key
	for opt := range strings.SplitSeq(opts, ",") {
		if opt == "required" {
			s.required = true
		}
		if opt == "encrypted" {
			s.encrypted = true
		}
		if strings.HasPrefix(opt, "backend=") {
			// A field's own pin applies only when no ancestor pin is in
			// effect (isEmpty) and the field is not inside a []struct
			// element (locked), where the element is atomic to the list's
			// backend and an own pin could never find data.
			if isEmpty && !scope.locked {
				s.sources = append(s.sources, opt[len("backend="):])
			}
		}
	}
}

// candidate is one backend's view at the current nesting level: the content
// (carrying the encoder used to decode its values) and the data map to look a
// field's key up in.
type candidate struct {
	name    string
	content *backend.Content
	data    encoder.Data
}

// resolve populates the bound field tree from the registered backends. Fields
// are resolved per leaf: each field independently picks the first backend (in
// registration order) that provides its key, honouring the `backend=` pins, so
// a nested struct can be filled from several backends at once.
func (l *Loader) resolve(fields []*field) error {
	cands := make([]candidate, 0, len(l.backend))
	for _, s := range l.backend {
		c, ok := l.maps[s]
		if !ok {
			continue
		}
		cands = append(cands, candidate{name: s.String(), content: c, data: c.Data})
	}
	return l.resolveWith(fields, cands)
}

// resolveWith populates the bound field tree from the given candidates. It is
// the shared tail of resolve and SubConfig.Load, so a deferred sub-document is
// resolved (and validated) exactly like the snapshot it was captured from.
//
// No failure stops the load: the fields that can be resolved are, and every
// failure is returned, joined: first the missing required keys outside lists,
// then, in resolve order, the decode failures and the missing required keys
// of list elements (gathered while resolving).
func (l *Loader) resolveWith(fields []*field, cands []candidate) error {
	var gerr []error
	l.resolveFields(fields, cands, &gerr)
	// The found flags are final only once every field has been resolved.
	return errors.Join(append(validateRequired(fields), gerr...)...)
}

// backendRegistered reports whether a backend with the given name is registered.
func (l *Loader) backendRegistered(name string) bool {
	for _, s := range l.backend {
		if s.String() == name {
			return true
		}
	}
	return false
}

// filterCandidates keeps only the candidates whose backend is named in sources,
// preserving registration order. An empty sources means "any backend".
func filterCandidates(cands []candidate, sources []string) []candidate {
	if len(sources) == 0 {
		return cands
	}
	out := make([]candidate, 0, len(cands))
	for _, c := range cands {
		if slices.Contains(sources, c.name) {
			out = append(out, c)
		}
	}
	return out
}

// resolveFields resolves every field against the candidate backends visible at
// this nesting level. Each field's effective `backend=` sources are already
// baked into f.sources by parseType (an ancestor pin has overridden any own
// pin), so resolve just filters the candidates by them: the filter is the lock.
// An empty f.sources filters to every candidate (a no-op), a non-empty one
// narrows to exactly the pinned backends — including inside []struct elements,
// whose candidate list is already the single backend that supplied the list.
func (l *Loader) resolveFields(fields []*field, cands []candidate, gerr *[]error) {
	for _, f := range fields {
		unsupported := false
		for _, name := range f.sources {
			if !l.backendRegistered(name) {
				// Record and skip this field instead of aborting the whole
				// load: one misconfigured pin must not discard every other
				// field's value. The error still surfaces via gerr.
				*gerr = append(*gerr, fmt.Errorf("the backend: '%s' is not supported", name))
				unsupported = true
				break
			}
		}
		if unsupported {
			continue
		}
		l.resolveField(f, filterCandidates(cands, f.sources), gerr)
		if f.found {
			f.origValue.Set(f.value)
		}
	}
}

// resolveField dispatches to the leaf, struct, list or sub-document resolver
// for f.
func (l *Loader) resolveField(f *field, cands []candidate, gerr *[]error) {
	switch {
	case f.spec.handling == handleSubConfig:
		l.resolveSubConfig(f, cands, gerr)
	case f.isList:
		l.resolveListField(f, cands, gerr)
	case len(f.subFields) != 0:
		l.resolveStructField(f, cands, gerr)
	default:
		l.resolveLeaf(f, cands, gerr)
	}
}

// resolveLeaf decodes a scalar (or encrypted) field from the first candidate
// that holds its key. A decode/decrypt failure is recorded but does not abort
// the whole load, and it leaves the field unfound so a tampered encrypted value
// is never silently loaded as a zero value.
func (l *Loader) resolveLeaf(f *field, cands []candidate, gerr *[]error) {
	for _, c := range cands {
		v, ok := c.data[f.key]
		if !ok {
			continue
		}
		if err := l.decodeLeaf(f, c.content, v); err != nil {
			*gerr = append(*gerr, err)
			continue
		}
		f.found = true
		return
	}
}

// decodeLeaf decodes a single leaf value into f, decrypting it first when the
// field carries the `encrypted` option. f.value is always addressable: bind
// only binds fields of a pointed-to struct or of a slice element.
func (l *Loader) decodeLeaf(f *field, c *backend.Content, v any) error {
	if f.encrypted {
		return l.decodeEncrypted(f, c, v)
	}
	return c.Encoder.Decode(v, f.value.Addr().Interface())
}

// resolveStructField resolves a nested struct field. Every candidate that holds
// the struct's key contributes its sub-document, so the subfields can be filled
// from different backends (each honouring precedence) — unless the struct is
// pinned, in which case the subfields' baked sources already lock them to the
// same backends.
func (l *Loader) resolveStructField(f *field, cands []candidate, gerr *[]error) {
	childCands := make([]candidate, 0, len(cands))
	for _, c := range cands {
		v, ok := c.data[f.key]
		if !ok {
			continue
		}
		childData, err := c.content.Encoder.DecodeData(v)
		if err != nil {
			*gerr = append(*gerr, err)
			continue
		}
		childCands = append(childCands, candidate{name: c.name, content: c.content, data: childData})
	}
	if len(childCands) == 0 {
		return
	}
	f.found = true
	l.resolveFields(f.subFields, childCands, gerr)
}

// resolveSubConfig captures the sub-document behind f instead of decoding it:
// every candidate that holds the key contributes its own view, so a later
// SubConfig.Load resolves the caller's target across the same sources, with the
// same precedence, as a nested struct field would be resolved here.
func (l *Loader) resolveSubConfig(f *field, cands []candidate, gerr *[]error) {
	sub := &SubConfig{loader: l, pin: f.sources, locked: f.spec.locked}
	for _, c := range cands {
		v, ok := c.data[f.key]
		if !ok {
			continue
		}
		data, err := c.content.Encoder.DecodeData(v)
		if err != nil {
			*gerr = append(*gerr, err)
			continue
		}
		sub.docs = append(sub.docs, subDoc{name: c.name, content: c.content, data: data})
	}
	if len(sub.docs) == 0 {
		return
	}
	if f.value.Kind() == reflect.Pointer {
		f.value.Set(reflect.ValueOf(sub))
	} else {
		f.value.Set(reflect.ValueOf(*sub))
	}
	f.found = true
}

// resolveListField resolves a []struct field. A list is taken whole from the
// first candidate that holds its key (list elements cannot be merged across
// backends), and each element's subfields are locked to that same backend:
// elemCands below holds only that one candidate, and the element subSpecs were
// parsed with locked=true so a subfield's own pin was already dropped (it could
// never find data off the list's backend).
func (l *Loader) resolveListField(f *field, cands []candidate, gerr *[]error) {
	for _, c := range cands {
		v, ok := c.data[f.key]
		if !ok {
			continue
		}
		newDatas, err := c.content.Encoder.DecodeDataList(v)
		if err != nil {
			*gerr = append(*gerr, err)
			continue
		}
		val := reflect.MakeSlice(f.value.Type(), len(newDatas), len(newDatas))
		f.value.Set(val)
		for i, newData := range newDatas {
			// Re-bind onto the real slice element so each subfield's origValue
			// targets the right struct field (by spec.index), regardless of
			// unexported/skipped/flattened fields. It also gives every element
			// fresh found flags, so a required subfield is validated per element.
			elemFields := bind(f.spec.subSpecs, f.value.Index(i))
			// elemCands is the single backend that supplied the list; because
			// the element subSpecs are locked (own pins dropped at parse time),
			// every subfield filters to this one candidate.
			elemCands := []candidate{{name: c.name, content: c.content, data: newData}}
			l.resolveFields(elemFields, elemCands, gerr)
			// The element's found flags are gone once this loop moves on, so its
			// required subfields are validated here. A missing one is collected,
			// so the other elements and the fields after the list still resolve.
			*gerr = append(*gerr, validateRequired(elemFields)...)
		}
		f.found = true
		return
	}
}

// validateRequired returns an error for every required field of the bound
// field tree that was not found. resolve sets the found flags at every depth,
// so a required field nested arbitrarily deep is validated too, but only below
// a found struct: the required keys of an absent optional struct do not apply,
// as nothing of it was configured. A list field has no subfields here:
// resolveListField validates the fields of each element.
func validateRequired(fields []*field) []error {
	var missing []error
	for _, f := range fields {
		switch {
		case f.found:
			missing = append(missing, validateRequired(f.subFields)...)
		case f.required:
			missing = append(missing, fmt.Errorf("required key '%s' for field '%s' not found", f.key, f.name))
		}
	}
	return missing
}

// decodeEncrypted resolves a leaf field tagged with the `encrypted` option.
// The raw value is decoded into a string with the content's own encoder and
// handed to the crypto, which decrypts ENC(...) values and passes plain
// values through unchanged.
func (l *Loader) decodeEncrypted(f *field, c *backend.Content, v any) error {
	var s string
	if err := c.Encoder.Decode(v, &s); err != nil {
		return err
	}
	s, err := l.crypto.DecryptValue(s)
	if err != nil {
		return fmt.Errorf("field '%s': %w", f.name, err)
	}
	target := f.value
	switch {
	case target.Kind() == reflect.Pointer && target.Type().Elem().Kind() == reflect.String:
		p := reflect.New(target.Type().Elem())
		p.Elem().SetString(s)
		target.Set(p)
	case target.Kind() == reflect.String:
		target.SetString(s)
	default:
		return fmt.Errorf("field '%s': 'encrypted' option requires a string or *string field", f.name)
	}
	return nil
}
