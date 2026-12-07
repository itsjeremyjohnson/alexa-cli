package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// minSecretLen is the shortest value redacted. Shorter cookie values (such as
// "en") would match ordinary text and corrupt output. Redaction is best
// effort.
const minSecretLen = 8

const redacted = "[redacted]"

// secrets holds the values that must never be printed: the cookies selected
// for sending and the --cookie values, which include the csrf header value.
type secrets struct {
	values []string
}

func (s *secrets) set(values []string) {
	s.values = nil
	seen := map[string]bool{}
	for _, v := range values {
		// All-whitespace values would match indentation and padding.
		if len(v) < minSecretLen || seen[v] || strings.TrimSpace(v) == "" {
			continue
		}
		seen[v] = true
		s.values = append(s.values, v)
		// A secret echoed inside a JSON string may arrive escaped.
		if b, err := json.Marshal(v); err == nil {
			if esc := string(b[1 : len(b)-1]); esc != v && !seen[esc] {
				seen[esc] = true
				s.values = append(s.values, esc)
			}
		}
	}
	// Replace longer values first so one secret containing another is
	// removed whole.
	for i := 1; i < len(s.values); i++ {
		for j := i; j > 0 && len(s.values[j]) > len(s.values[j-1]); j-- {
			s.values[j], s.values[j-1] = s.values[j-1], s.values[j]
		}
	}
}

// add redacts more values from now on, such as a token a response carried.
func (s *secrets) add(values ...string) {
	s.set(append(append([]string(nil), s.values...), values...))
}

func (s *secrets) redact(text string) string {
	for _, v := range s.values {
		text = strings.ReplaceAll(text, v, redacted)
	}
	return text
}

func (s *secrets) contains(text string) bool {
	for _, v := range s.values {
		if strings.Contains(text, v) {
			return true
		}
	}
	return false
}

// redactWriter buffers output by line and redacts each complete line before
// passing it on, so a secret split across two writes is still caught. Flush
// writes any final partial line.
type redactWriter struct {
	out     io.Writer
	secrets *secrets
	buf     bytes.Buffer
}

func (w *redactWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for {
		i := bytes.IndexByte(w.buf.Bytes(), '\n')
		if i < 0 {
			return len(p), nil
		}
		line := w.buf.Next(i + 1)
		if _, err := io.WriteString(w.out, w.secrets.redact(string(line))); err != nil {
			return len(p), err
		}
	}
}

func (w *redactWriter) Flush() {
	if w.buf.Len() > 0 {
		io.WriteString(w.out, w.secrets.redact(w.buf.String()))
		w.buf.Reset()
	}
}

// Limits on JSON re-encoding. A small response can nest deeply or hold
// many leaves; these keep the output bounded and fail early.
const (
	maxJSONDepth       = 32        // deeper nesting is an error
	maxJSONIndentLevel = 16        // deeper levels are printed without more indentation
	maxJSONOutputBytes = 256 << 20 // re-encoded output beyond this is an error
)

// redactJSON re-encodes raw JSON indented by two spaces, with every secret
// removed from strings, keys and numbers, keeping key order. The result is
// always valid JSON; invalid input or a limit above is an error.
func redactJSON(raw []byte, s *secrets) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	e := &jsonEncoder{dec: dec, secrets: s}
	if err := e.value(0); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("response is not valid JSON: data after the value")
	}
	return e.out.Bytes(), nil
}

type jsonEncoder struct {
	dec     *json.Decoder
	secrets *secrets
	out     bytes.Buffer
}

var errJSONTooLarge = fmt.Errorf("response is too large to print as JSON (over %d MiB re-encoded)", maxJSONOutputBytes>>20)

func (e *jsonEncoder) check() error {
	if e.out.Len() > maxJSONOutputBytes {
		return errJSONTooLarge
	}
	return nil
}

func (e *jsonEncoder) newline(level int) {
	if level > maxJSONIndentLevel {
		level = maxJSONIndentLevel
	}
	e.out.WriteByte('\n')
	for i := 0; i < level; i++ {
		e.out.WriteString("  ")
	}
}

// value copies one JSON value whose opening token sits at nesting level
// depth.
func (e *jsonEncoder) value(depth int) error {
	tok, err := e.dec.Token()
	if err != nil {
		return fmt.Errorf("response is not valid JSON: %w", err)
	}
	switch t := tok.(type) {
	case json.Delim:
		if t != '{' && t != '[' {
			return fmt.Errorf("response is not valid JSON: unexpected %v", t)
		}
		if depth+1 > maxJSONDepth {
			return fmt.Errorf("response nests deeper than %d levels; not printed as JSON", maxJSONDepth)
		}
		closer := byte('}')
		if t == '[' {
			closer = ']'
		}
		e.out.WriteByte(byte(t))
		n := 0
		for ; e.dec.More(); n++ {
			if n > 0 {
				e.out.WriteByte(',')
			}
			e.newline(depth + 1)
			if t == '{' {
				k, err := e.dec.Token()
				if err != nil {
					return fmt.Errorf("response is not valid JSON: %w", err)
				}
				key, _ := k.(string)
				writeString(&e.out, e.secrets.redact(key))
				e.out.WriteString(": ")
			}
			if err := e.value(depth + 1); err != nil {
				return err
			}
			if err := e.check(); err != nil {
				return err
			}
		}
		if _, err := e.dec.Token(); err != nil {
			return fmt.Errorf("response is not valid JSON: %w", err)
		}
		if n > 0 {
			e.newline(depth)
		}
		e.out.WriteByte(closer)
	case string:
		writeString(&e.out, e.secrets.redact(t))
	case json.Number:
		if e.secrets.contains(t.String()) {
			writeString(&e.out, redacted)
		} else {
			e.out.WriteString(t.String())
		}
	case bool:
		fmt.Fprint(&e.out, t)
	case nil:
		e.out.WriteString("null")
	}
	return e.check()
}

func writeString(out *bytes.Buffer, v string) {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
	out.Truncate(out.Len() - 1) // Encode appends a newline
}
