package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// schemaVersion is the "schema" value of every JSON document the tool
// prints from its own models. It changes only when a field changes meaning
// or goes away.
const schemaVersion = 1

// column describes one table column. Key is its name for --fields and the
// tsv header, and matches the JSON field of the same data where one exists.
type column struct {
	Key, Header string
	// Wide columns appear only with -o wide, in tsv output, or by name in
	// --fields.
	Wide bool
	// Short columns hold ids; the default table shows their last 8
	// characters, which commands accept in place of the full id.
	Short bool
	// Status cells are colored on a terminal: green for true, ENABLED and
	// online, red for false, DISABLED and offline.
	Status bool
}

// result is what a command produces. One renderer prints it in the chosen
// format, so every output path redacts the same way.
type result struct {
	// Kind names a list ("devices", "groups", "routines"): JSON output is
	// {"schema":1,"<Kind>":[Items...]} and jsonl prints one item per line.
	Kind  string
	Items []any
	// Object is a single JSON document, for results that are not lists.
	Object any
	// Raw is Amazon's response body, printed by --raw.
	Raw []byte
	// Columns and Rows are the table, tsv and ids view.
	Columns []column
	Rows    [][]string
	// Message replaces the table in table and wide output when set.
	Message string
	// Footer is a note printed to stderr after the output.
	Footer string
}

// outputFormat is the chosen -o value, with --json as -o json.
func (o *options) outputFormat() string {
	if o.output != "" {
		return o.output
	}
	if o.json {
		return "json"
	}
	return "table"
}

// machine reports whether stdout carries data for a program: JSON, jsonl,
// tsv, ids or --raw. Progress lines then go to stderr.
func (o *options) machine() bool {
	switch o.outputFormat() {
	case "table", "wide":
		return o.raw
	}
	return true
}

// checkOutputFlags refuses contradictory output flags before anything runs.
func checkOutputFlags(o *options) error {
	if o.json && o.output != "" && o.output != "json" {
		return usagef("--json and -o %s ask for different formats; use one", o.output)
	}
	if o.raw && (o.output != "" || o.json || len(o.fields) > 0) {
		return usagef("--raw prints Amazon's body as it is; it does not combine with -o, --json or --fields")
	}
	return nil
}

// isTerminal reports whether v is a terminal. Tests replace it.
var isTerminal = func(v any) bool {
	f, ok := v.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// render prints res in the chosen format.
func (a *app) render(res *result) error {
	if res.Footer != "" {
		defer fmt.Fprintln(a.stderr, res.Footer)
	}
	if a.opts.raw {
		raw := res.Raw
		if raw == nil {
			raw = []byte("{}")
		}
		return a.printJSON(raw)
	}
	switch f := a.opts.outputFormat(); f {
	case "json", "jsonl":
		return a.renderJSON(res, f == "jsonl")
	case "tsv":
		cols, err := a.pickColumns(res, true)
		if err != nil {
			return err
		}
		a.renderTSV(cols, res)
		return nil
	case "ids":
		i := columnIndex(res.Columns, "id")
		if i < 0 {
			return usagef("-o ids: %s prints no ids", a.cmd.name())
		}
		for _, r := range res.Rows {
			fmt.Fprintln(a.stdout, a.secrets.redact(r[i]))
		}
		return nil
	default:
		if res.Message != "" && len(a.opts.fields) == 0 {
			fmt.Fprintln(a.stdout, res.Message)
			return nil
		}
		if res.Columns == nil {
			return nil
		}
		wide := f == "wide"
		cols, err := a.pickColumns(res, wide)
		if err != nil {
			return err
		}
		a.renderTable(res.Columns, cols, res.Rows, wide)
		return nil
	}
}

func columnIndex(cols []column, key string) int {
	for i, c := range cols {
		if c.Key == key {
			return i
		}
	}
	return -1
}

// pickColumns returns the indexes of the columns to print: --fields in its
// order, else every column when all is true, else the default ones.
func (a *app) pickColumns(res *result, all bool) ([]int, error) {
	var idx []int
	if len(a.opts.fields) > 0 {
		for _, f := range a.opts.fields {
			i := columnIndex(res.Columns, f)
			if i < 0 {
				return nil, a.unknownField(f, res)
			}
			idx = append(idx, i)
		}
		return idx, nil
	}
	for i, c := range res.Columns {
		if all || !c.Wide {
			idx = append(idx, i)
		}
	}
	return idx, nil
}

func (a *app) unknownField(f string, res *result) error {
	keys := make([]string, len(res.Columns))
	for i, c := range res.Columns {
		keys[i] = c.Key
	}
	return usagef("--fields: %s has no field %q; its fields are %s", a.cmd.name(), f, strings.Join(keys, ", "))
}

// renderTable prints aligned columns. Cells are redacted before alignment
// so the padding does not reveal a secret's length. On a terminal the last
// column is cut to fit $COLUMNS (default 100) and status cells are colored
// unless NO_COLOR is set; piped output is never cut or colored.
func (a *app) renderTable(all []column, idx []int, rows [][]string, wide bool) {
	cols := make([]column, len(idx))
	for i, j := range idx {
		cols[i] = all[j]
	}
	cells := make([][]string, 0, len(rows)+1)
	head := make([]string, len(cols))
	for i, c := range cols {
		head[i] = c.Header
	}
	cells = append(cells, head)
	for _, r := range rows {
		line := make([]string, len(idx))
		for i, j := range idx {
			v := a.secrets.redact(r[j])
			if cols[i].Short && !wide {
				v = alexa.ShortID(v)
			}
			line[i] = v
		}
		cells = append(cells, line)
	}
	widths := make([]int, len(cols))
	for _, line := range cells {
		for i, v := range line {
			widths[i] = max(widths[i], utf8.RuneCountInString(v))
		}
	}
	limit := 0
	if a.ttyOut {
		limit = 100
		if n, err := strconv.Atoi(a.getenv("COLUMNS")); err == nil && n > 0 {
			limit = n
		}
	}
	color := a.ttyOut && a.getenv("NO_COLOR") == ""
	for n, line := range cells {
		var b strings.Builder
		used := 0
		for i, v := range line {
			last := i == len(line)-1
			if last && limit > 0 {
				if room := limit - used; room >= 2 && utf8.RuneCountInString(v) > room {
					v = string([]rune(v)[:room-1]) + "…"
				}
			}
			shown := v
			if color && n > 0 && cols[i].Status {
				shown = colorStatus(v)
			}
			b.WriteString(shown)
			if !last {
				pad := widths[i] - utf8.RuneCountInString(v) + 2
				b.WriteString(strings.Repeat(" ", pad))
				used += widths[i] + 2
			}
		}
		fmt.Fprintln(a.stdout, b.String())
	}
}

func colorStatus(v string) string {
	switch strings.ToLower(v) {
	case "true", "enabled", "online", "yes":
		return "\x1b[32m" + v + "\x1b[0m"
	case "false", "disabled", "offline", "no":
		return "\x1b[31m" + v + "\x1b[0m"
	}
	return v
}

// renderTSV prints a header of column keys and one line per row, with tabs
// and line breaks inside cells replaced by spaces.
func (a *app) renderTSV(idx []int, res *result) {
	clean := strings.NewReplacer("\t", " ", "\n", " ", "\r", " ")
	keys := make([]string, len(idx))
	for i, j := range idx {
		keys[i] = res.Columns[j].Key
	}
	fmt.Fprintln(a.stdout, strings.Join(keys, "\t"))
	for _, r := range res.Rows {
		line := make([]string, len(idx))
		for i, j := range idx {
			line[i] = clean.Replace(a.secrets.redact(r[j]))
		}
		fmt.Fprintln(a.stdout, strings.Join(line, "\t"))
	}
}

// renderJSON prints the model: a list in its schema envelope, one item per
// line for jsonl, or the single Object. --fields keeps only the named keys
// of each item. Everything passes through redactJSON.
func (a *app) renderJSON(res *result, lines bool) error {
	items := res.Items
	if res.Kind == "" {
		if res.Object == nil {
			return usagef("%s has no JSON output", a.cmd.name())
		}
		items = []any{res.Object}
	}
	docs := make([][]byte, len(items))
	for i, it := range items {
		b, err := json.Marshal(it)
		if err != nil {
			return err
		}
		if len(a.opts.fields) > 0 {
			if b, err = a.selectKeys(b, res); err != nil {
				return err
			}
		}
		docs[i] = b
	}
	if lines {
		for _, d := range docs {
			out, err := redactJSON(d, a.secrets)
			if err != nil {
				return err
			}
			var c bytes.Buffer
			if err := json.Compact(&c, out); err != nil {
				return err
			}
			c.WriteByte('\n')
			if _, err := c.WriteTo(a.stdout); err != nil {
				return err
			}
		}
		return nil
	}
	if res.Kind == "" {
		return a.printJSON(docs[0])
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"schema":%d,%q:[`, schemaVersion, res.Kind)
	for i, d := range docs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(d)
	}
	b.WriteString("]}")
	return a.printJSON(b.Bytes())
}

// selectKeys keeps the --fields keys of one JSON object, in --fields order.
// A field that is a table column but not a JSON key is left out.
func (a *app) selectKeys(obj []byte, res *result) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(obj, &m); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteByte('{')
	n := 0
	for _, f := range a.opts.fields {
		v, ok := m[f]
		if !ok {
			if columnIndex(res.Columns, f) < 0 {
				return nil, a.unknownField(f, res)
			}
			continue
		}
		if n > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f)
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
		n++
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// printJSON prints raw indented, with secrets removed. Invalid JSON is an
// error (exit 1) and prints nothing, so JSON output is always valid JSON.
func (a *app) printJSON(raw []byte) error {
	out, err := redactJSON(raw, a.secrets)
	if err != nil {
		return err
	}
	out = append(out, '\n')
	_, err = a.stdout.Write(out)
	return err
}

// info is where progress and target lines go: stdout for tables, stderr
// when stdout carries data for a program.
func (a *app) info() io.Writer {
	if a.opts.machine() {
		return a.stderr
	}
	return a.stdout
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func boolCell(b *bool) string {
	if b == nil {
		return "-"
	}
	return strconv.FormatBool(*b)
}
