package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// maxDepth bounds the nesting of a document. A configuration needs seven
// levels; the limit only keeps hostile input from exhausting the stack.
const maxDepth = 100

// kind is the JSON type of a node. Integers and other numbers are separate
// kinds because the schema distinguishes 8 from 8.0: a setting that counts
// something does not accept a number written with a fraction.
type kind uint8

const (
	kindNull kind = iota
	kindBool
	kindInt
	kindFloat
	kindString
	kindList
	kindObject
)

// node is one JSON value with the order of object members preserved.
//
// The reader works on nodes rather than on typed structs, because it has to
// see what a struct hides: members the schema does not have, a member that is
// missing rather than empty, and numbers as they were written.
type node struct {
	kind    kind
	boolean bool
	literal string // the number as written, for kindInt and kindFloat
	text    string
	// lone reports that text was written with an unpaired UTF-16 surrogate
	// escape. encoding/json replaces such an escape by U+FFFD; the document
	// must be rejected instead of being silently altered.
	lone    bool
	items   []node
	members []member
}

type member struct {
	key   string
	value node
}

func boolNode(value bool) node     { return node{kind: kindBool, boolean: value} }
func intNode(value int) node       { return node{kind: kindInt, literal: strconv.Itoa(value)} }
func stringNode(value string) node { return node{kind: kindString, text: value} }
func listNode(items ...node) node  { return node{kind: kindList, items: items} }
func objectNode(members ...member) node {
	return node{kind: kindObject, members: members}
}

// floatNode writes integral values without a fraction, so that a timeout of
// eight seconds reads 8 whether it was entered as 8 or 8.0.
func floatNode(value float64) node {
	if value == math.Trunc(value) && math.Abs(value) < 1<<53 {
		return node{kind: kindInt, literal: strconv.FormatFloat(value, 'f', -1, 64)}
	}
	// Same thresholds as encoding/json, which follows ECMAScript.
	format := byte('f')
	if abs := math.Abs(value); abs < 1e-6 || abs >= 1e21 {
		format = 'e'
	}
	return node{kind: kindFloat, literal: strconv.FormatFloat(value, format, -1, 64)}
}

func stringList(values []string) node {
	list := node{kind: kindList}
	for _, value := range values {
		list.items = append(list.items, stringNode(value))
	}
	return list
}

// lookup returns the member of an object with the given key.
func (n node) lookup(key string) (node, bool) {
	for _, m := range n.members {
		if m.key == key {
			return m.value, true
		}
	}
	return node{}, false
}

func (n node) has(key string) bool {
	_, ok := n.lookup(key)
	return ok
}

// set replaces the member with the given key or appends a new one.
func (n *node) set(key string, value node) {
	for i := range n.members {
		if n.members[i].key == key {
			n.members[i].value = value
			return
		}
	}
	n.members = append(n.members, member{key: key, value: value})
}

// setDefault adds the member unless the object already has one with that key.
func (n *node) setDefault(key string, value node) {
	if !n.has(key) {
		n.members = append(n.members, member{key: key, value: value})
	}
}

// number returns the value of a numeric node.
func (n node) number() (float64, error) {
	return strconv.ParseFloat(n.literal, 64)
}

// plain converts a scalar node of a configuration to the Go value used in a
// [Change].
func (n node) plain() any {
	switch n.kind {
	case kindBool:
		return n.boolean
	case kindInt:
		value, _ := strconv.Atoi(n.literal) // a validated integer fits an int
		return value
	case kindFloat:
		value, _ := n.number() // out of range reads as infinity
		return value
	case kindString:
		return n.text
	}
	return nil
}

// decode parses a JSON document of at most limit bytes.
//
// Beyond what encoding/json checks, it rejects input that is not valid UTF-8,
// objects with duplicate keys and excessive nesting, and it accepts one
// leading byte order mark. NaN and Infinity are not JSON and are rejected too.
func decode(data []byte, limit int) (node, error) {
	if len(data) > limit {
		return node{}, tooLarge(limit)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) || !json.Valid(data) {
		return node{}, invalid("", msgInvalidJSON)
	}
	d := decoder{data: data, tokens: json.NewDecoder(bytes.NewReader(data))}
	d.tokens.UseNumber()
	root, err := d.value(0)
	if err != nil {
		return node{}, invalid("", msgInvalidJSON)
	}
	return root, nil
}

var (
	errDuplicateKey = errors.New("duplicate object key")
	errTooDeep      = errors.New("nesting too deep")
	errUnexpected   = errors.New("unexpected token")
)

type decoder struct {
	data   []byte
	tokens *json.Decoder
}

func (d *decoder) value(depth int) (node, error) {
	start := d.tokens.InputOffset()
	token, err := d.tokens.Token()
	if err != nil {
		return node{}, err
	}
	switch token := token.(type) {
	case json.Delim:
		if depth >= maxDepth {
			return node{}, errTooDeep
		}
		switch token {
		case '{':
			return d.object(depth + 1)
		case '[':
			return d.list(depth + 1)
		}
		return node{}, errUnexpected
	case string:
		raw := d.data[start:d.tokens.InputOffset()]
		return node{kind: kindString, text: token, lone: hasLoneSurrogate(raw)}, nil
	case json.Number:
		if strings.ContainsAny(token.String(), ".eE") {
			return node{kind: kindFloat, literal: token.String()}, nil
		}
		return node{kind: kindInt, literal: token.String()}, nil
	case bool:
		return boolNode(token), nil
	}
	return node{}, nil // JSON null
}

func (d *decoder) object(depth int) (node, error) {
	object := node{kind: kindObject}
	seen := make(map[string]bool)
	for d.tokens.More() {
		token, err := d.tokens.Token()
		if err != nil {
			return node{}, err
		}
		key, ok := token.(string)
		if !ok {
			return node{}, errUnexpected
		}
		if seen[key] {
			return node{}, errDuplicateKey
		}
		seen[key] = true
		value, err := d.value(depth)
		if err != nil {
			return node{}, err
		}
		object.members = append(object.members, member{key: key, value: value})
	}
	if _, err := d.tokens.Token(); err != nil { // the closing brace
		return node{}, err
	}
	return object, nil
}

func (d *decoder) list(depth int) (node, error) {
	list := node{kind: kindList}
	for d.tokens.More() {
		item, err := d.value(depth)
		if err != nil {
			return node{}, err
		}
		list.items = append(list.items, item)
	}
	if _, err := d.tokens.Token(); err != nil { // the closing bracket
		return node{}, err
	}
	return list, nil
}

// hasLoneSurrogate reports whether the JSON string literal in raw contains a
// \uXXXX escape of a surrogate that is not part of a valid pair. raw may start
// with the separators and white space that precede the literal.
func hasLoneSurrogate(raw []byte) bool {
	open := bytes.IndexByte(raw, '"')
	if open < 0 {
		return false
	}
	s := raw[open+1:]
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			continue
		}
		i++ // the escaped character
		if i >= len(s) || s[i] != 'u' {
			continue
		}
		unit := hexUnit(s[i+1:])
		i += 4
		if !utf16.IsSurrogate(unit) {
			continue
		}
		// A high surrogate must be followed directly by an escaped low one.
		if unit >= 0xdc00 || i+2 >= len(s) || s[i+1] != '\\' || s[i+2] != 'u' {
			return true
		}
		if low := hexUnit(s[i+3:]); low < 0xdc00 || low > 0xdfff {
			return true
		}
		i += 6
	}
	return false
}

// hexUnit returns the UTF-16 code unit written as four hexadecimal digits at
// the start of s. The digits are there: the input has passed json.Valid.
func hexUnit(s []byte) rune {
	var unit rune
	for _, c := range s[:4] {
		switch {
		case c >= 'a':
			c -= 'a' - 10
		case c >= 'A':
			c -= 'A' - 10
		default:
			c -= '0'
		}
		unit = unit<<4 | rune(c)
	}
	return unit
}

// encodeFile renders a document the way configuration files and backups are
// stored: two-space indentation, a trailing newline and no escaping beyond
// what JSON requires. It rejects results larger than limit bytes.
func encodeFile(n node, limit int) ([]byte, error) {
	data := appendIndented(nil, n, "")
	data = append(data, '\n')
	if len(data) > limit {
		return nil, tooLarge(limit)
	}
	return data, nil
}

func appendIndented(dst []byte, n node, indent string) []byte {
	const step = "  "
	switch n.kind {
	case kindList:
		if len(n.items) == 0 {
			return append(dst, "[]"...)
		}
		dst = append(dst, '[')
		for i, item := range n.items {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, '\n')
			dst = append(dst, indent+step...)
			dst = appendIndented(dst, item, indent+step)
		}
		dst = append(dst, '\n')
		dst = append(dst, indent...)
		return append(dst, ']')
	case kindObject:
		if len(n.members) == 0 {
			return append(dst, "{}"...)
		}
		dst = append(dst, '{')
		for i, m := range n.members {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, '\n')
			dst = append(dst, indent+step...)
			dst = appendString(dst, m.key)
			dst = append(dst, ": "...)
			dst = appendIndented(dst, m.value, indent+step)
		}
		dst = append(dst, '\n')
		dst = append(dst, indent...)
		return append(dst, '}')
	}
	return appendScalar(dst, n)
}

func appendCompact(dst []byte, n node) []byte {
	switch n.kind {
	case kindList:
		dst = append(dst, '[')
		for i, item := range n.items {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendCompact(dst, item)
		}
		return append(dst, ']')
	case kindObject:
		dst = append(dst, '{')
		for i, m := range n.members {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendString(dst, m.key)
			dst = append(dst, ':')
			dst = appendCompact(dst, m.value)
		}
		return append(dst, '}')
	}
	return appendScalar(dst, n)
}

func appendScalar(dst []byte, n node) []byte {
	switch n.kind {
	case kindBool:
		return strconv.AppendBool(dst, n.boolean)
	case kindInt, kindFloat:
		return append(dst, n.literal...)
	case kindString:
		return appendString(dst, n.text)
	}
	return append(dst, "null"...)
}

// appendString quotes s, escaping only quotes, backslashes and control
// characters. Other text, including <, > and &, stays readable.
func appendString(dst []byte, s string) []byte {
	const hex = "0123456789abcdef"
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			dst = append(dst, `\"`...)
		case c == '\\':
			dst = append(dst, `\\`...)
		case c == '\n':
			dst = append(dst, `\n`...)
		case c == '\r':
			dst = append(dst, `\r`...)
		case c == '\t':
			dst = append(dst, `\t`...)
		case c == '\b':
			dst = append(dst, `\b`...)
		case c == '\f':
			dst = append(dst, `\f`...)
		case c < 0x20:
			dst = append(dst, `\u00`...)
			dst = append(dst, hex[c>>4], hex[c&0xf])
		default:
			dst = append(dst, c)
		}
	}
	return append(dst, '"')
}
