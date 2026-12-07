// Command anonymize turns alexa --json dumps into test fixtures. It keeps
// every key and the JSON type of every value, and replaces names, ids,
// serial numbers and other free text with stable pseudonyms, so the same
// source string gets the same pseudonym in every file of one run. That keeps
// the link between an endpoint's serial number and its Alexa device.
//
// Usage:
//
//	go run ./internal/tools/anonymize -out internal/alexa/testdata endpoints_full.json alexa_devices.json groups.json
//
// Each input FILE is written to DIR under the same base name. Upper-case
// enum values such as LIGHT or REACHABLE, and language tags such as en-US,
// are kept as they are; everything else that is a string is replaced.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

func main() {
	out := flag.String("out", "", "directory to write the anonymized files to")
	flag.Parse()
	if *out == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: anonymize -out DIR FILE...")
		os.Exit(2)
	}
	a := newAnonymizer()
	for _, path := range flag.Args() {
		if err := a.file(path, filepath.Join(*out, filepath.Base(path))); err != nil {
			fmt.Fprintln(os.Stderr, "anonymize:", err)
			os.Exit(1)
		}
	}
}

func (a *anonymizer) file(in, out string) error {
	f, err := os.Open(in)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := a.anonymize(f)
	if err != nil {
		return fmt.Errorf("%s: %w", in, err)
	}
	return os.WriteFile(out, b, 0o644)
}

var (
	enumRE     = regexp.MustCompile(`^[A-Z][A-Z_]*$`)
	languageRE = regexp.MustCompile(`^[a-z]{2}-[A-Z]{2}$`)
	uuidRE     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	serialRE   = regexp.MustCompile(`^[A-Z0-9]{8,}$`)
	digitRE    = regexp.MustCompile(`[0-9]`)
)

// nameKeys hold display names, which become "Name N".
var nameKeys = map[string]bool{
	"accountName": true, "friendlyName": true, "text": true, "name": true,
	"friendlyDescription": true, "deviceTypeFriendlyName": true, "description": true,
}

// Keep reports whether a string value is kept as it is: an upper-case enum
// or a language tag, never under a key that holds a display name.
func Keep(key, s string) bool {
	if nameKeys[key] {
		return false
	}
	return enumRE.MatchString(s) || languageRE.MatchString(s)
}

type anonymizer struct {
	seen map[string]string
	n    int
}

func newAnonymizer() *anonymizer { return &anonymizer{seen: map[string]string{}} }

// pseudonym returns the stable replacement for s, shaped like s: amzn1.
// ids keep their prefix, UUIDs stay UUID-shaped, serial-like strings stay
// upper-case alphanumeric, names read "Name N".
func (a *anonymizer) pseudonym(key, s string) string {
	if p, ok := a.seen[s]; ok {
		return p
	}
	a.n++
	var p string
	switch {
	case strings.HasPrefix(s, "amzn1."):
		p = s[:strings.LastIndex(s, ".")+1] + fmt.Sprintf("anon-%04d", a.n)
	case uuidRE.MatchString(s):
		p = fmt.Sprintf("00000000-0000-4000-8000-%012d", a.n)
	case serialRE.MatchString(s) && digitRE.MatchString(s):
		p = fmt.Sprintf("SER%08d", a.n)
	case nameKeys[key]:
		p = fmt.Sprintf("Name %d", a.n)
	default:
		p = fmt.Sprintf("s%04d", a.n)
	}
	a.seen[s] = p
	return p
}

// anonymizeKey replaces object keys that are themselves identifiers, such
// as the entity ids that key deduplicatedAliasesByEntityId.
func (a *anonymizer) anonymizeKey(k string) string {
	if strings.HasPrefix(k, "amzn1.") || uuidRE.MatchString(k) ||
		(serialRE.MatchString(k) && digitRE.MatchString(k)) || (len(k) >= 16 && digitRE.MatchString(k)) {
		return a.pseudonym("", k)
	}
	return k
}

func (a *anonymizer) anonymize(r io.Reader) ([]byte, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(a.value("", v)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *anonymizer) value(key string, v any) any {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys) // stable pseudonym numbering
		out := make(map[string]any, len(t))
		for _, k := range keys {
			out[a.anonymizeKey(k)] = a.value(k, t[k])
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = a.value(key, e)
		}
		return out
	case string:
		if t == "" || Keep(key, t) {
			return t
		}
		return a.pseudonym(key, t)
	}
	return v // numbers, booleans, null
}
