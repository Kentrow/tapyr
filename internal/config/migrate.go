package config

import (
	"bytes"
	"cmp"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Migration is the text of a file converted to the current version of the
// format.
type Migration struct {
	// Data is the converted text; it is the text of the file when nothing
	// has to change.
	Data []byte
	// Warnings are the places the conversion leaves to the user: comments
	// and documents embedded in other ones.
	Warnings Diagnostics

	file string
	// before holds the lines of the file with their line endings, after
	// what each one becomes: nothing, one line or several.
	before, after []string
}

// Changed tells whether the conversion changes the file.
func (m *Migration) Changed() bool { return !slices.Equal(m.before, m.after) }

// ListFiles returns the YAML files of paths (files, or directories
// scanned recursively), as Load reads them.
func ListFiles(paths []string) ([]string, Diagnostics) { return collectFiles(paths) }

// Migrate converts the text of a file to the current version of the format.
// It edits the text in place: comments, order and layout stay. Documents of
// the current version and of other programs are left as they are. The
// result is read again and compared with the conversion Load does in
// memory: a file is converted completely, or an error says why not.
func (l *Loader) Migrate(file string, data []byte) (*Migration, error) {
	lines := strings.SplitAfter(string(data), "\n")
	m := &Migration{Data: data, file: file, before: lines, after: lines}
	if !bytes.Contains(data, []byte(deprecatedAPIVersion)) {
		return m, nil
	}
	parsed, err := parseYAMLDocuments(data)
	if err != nil {
		return nil, Diagnostics{yamlDiagnostic(file, data, err)}
	}
	everyKind := make(map[Kind]bool, len(allKinds))
	for _, k := range allKinds {
		everyKind[k] = true
	}
	var want []any
	var edits []edit
	var diags Diagnostics
	for _, doc := range parsed {
		if doc.Body == nil {
			continue
		}
		b := newTreeBuilder(file)
		v, err := b.convert(doc.Body, nil, nil, false)
		tree, _ := v.(map[string]any)
		if tree["apiVersion"] != deprecatedAPIVersion {
			if err != nil {
				diags = append(diags, treeDiagnostic(file, err))
			}
			want = append(want, v)
			continue
		}
		k, d := envelopeKind(tree, b.index, everyKind)
		if d != nil {
			diags = append(diags, *d)
			continue
		}
		raw := &rawDocument{kind: k, tree: tree, src: &Source{File: file, positions: b.index}, index: b.index}
		e, d2 := l.convert(raw)
		if len(d2) == 0 {
			_, d2 = l.decode(raw)
		}
		diags = append(diags, d2...)
		edits = append(edits, e...)
		want = append(want, tree)
	}
	if len(diags) > 0 {
		return nil, diags.Sorted()
	}

	m.after = slices.Clone(lines)
	if diags := applyEdits(file, m.after, edits); len(diags) > 0 {
		return nil, diags.Sorted()
	}
	if len(edits) > 0 {
		for i, line := range m.after {
			m.after[i] = schemaCommentRe.ReplaceAllString(line, "${1}"+strings.TrimPrefix(APIVersion, "tapyr/")+"/")
		}
	}
	m.Data = []byte(strings.Join(m.after, ""))
	if got, err := parseTrees(file, m.Data); err != nil || !reflect.DeepEqual(got, want) {
		return nil, Diagnostics{{Pos: Position{File: file}, Message: "this file cannot be converted in place, because of the way it is written: convert it by hand"}}
	}
	at := 0
	for _, line := range m.after {
		for l := range strings.Lines(line) {
			at++
			if strings.Contains(l, deprecatedAPIVersion) {
				m.Warnings = append(m.Warnings, Diagnostic{Pos: Position{File: file, Line: at}, Message: fmt.Sprintf(
					"%s in a comment or inside another document is not converted: do it by hand, or give its text to tapyr migrate -", deprecatedAPIVersion)})
			}
		}
	}
	return m, nil
}

// schemaCommentRe is the version in the URL of a schema, in the comment
// editors read.
var schemaCommentRe = regexp.MustCompile(`(yaml-language-server:.*/)` + strings.TrimPrefix(deprecatedAPIVersion, "tapyr/") + `/`)

// parseTrees returns the documents of a file as trees.
func parseTrees(file string, data []byte) ([]any, error) {
	parsed, err := parseYAMLDocuments(data)
	if err != nil {
		return nil, err
	}
	var trees []any
	for _, doc := range parsed {
		if doc.Body == nil {
			continue
		}
		v, err := newTreeBuilder(file).convert(doc.Body, nil, nil, false)
		if err != nil {
			return nil, err
		}
		trees = append(trees, v)
	}
	return trees, nil
}

// applyEdits applies the edits to the lines of a file.
func applyEdits(file string, lines []string, edits []edit) Diagnostics {
	at := func(e edit) (line, column int) {
		if e.key != nil && e.kind != editValue {
			return e.key.Line, e.key.Column
		}
		return e.value.Line, e.value.Column
	}
	// From the end of a line, so that the columns before stay valid.
	slices.SortStableFunc(edits, func(a, b edit) int {
		al, ac := at(a)
		bl, bc := at(b)
		return cmp.Or(cmp.Compare(bl, al), cmp.Compare(bc, ac))
	})
	var diags Diagnostics
	for i, e := range edits {
		line, column := at(e)
		if i > 0 {
			// An anchor is converted once for all its aliases.
			if pl, pc := at(edits[i-1]); pl == line && pc == column && edits[i-1].kind == e.kind && edits[i-1].new == e.new {
				continue
			}
		}
		if line < 1 || line > len(lines) || !e.apply(&lines[line-1]) {
			diags = append(diags, Diagnostic{Pos: Position{File: file, Line: line, Column: column}, Message: e.byHand()})
		}
	}
	return diags
}

// byHand is the message of an edit that cannot be applied.
func (e edit) byHand() string {
	const why = " (an alias, a merge key or a value on several lines): do it by hand"
	switch e.kind {
	case editKey:
		return fmt.Sprintf("cannot rename %s to %s in this text%s", e.old, e.new, why)
	case editRemove:
		return fmt.Sprintf("cannot remove %s from this text%s", e.old, why)
	case editInsert:
		return fmt.Sprintf("cannot add default: %s to param %s in this text%s", e.new, e.old, why)
	}
	return fmt.Sprintf("cannot replace this value with %s in this text%s", e.new, why)
}

// apply applies the edit to its line, and tells whether it could.
func (e edit) apply(line *string) bool {
	keyAt := 0
	if e.key != nil {
		keyAt = runeOffset(*line, e.key.Column)
	}
	valueAt := runeOffset(*line, e.value.Column)
	if e.kind != editValue && e.key == nil || e.kind != editKey && e.kind != editValue && e.key.Line != e.value.Line || keyAt < 0 || e.kind != editKey && valueAt < 0 {
		return false
	}
	switch e.kind {
	case editKey:
		end := scalarEnd(*line, keyAt, e.old)
		if end < 0 {
			return false
		}
		*line = (*line)[:keyAt] + quoteLike((*line)[keyAt:end], e.new) + (*line)[end:]
	case editValue:
		end := scalarEnd(*line, valueAt, e.old)
		if end < 0 {
			return false
		}
		*line = (*line)[:valueAt] + quoteLike((*line)[valueAt:end], e.new) + (*line)[end:]
	case editInsert:
		end := scalarEnd(*line, valueAt, e.old)
		if end < 0 {
			return false
		}
		entry := "default: " + quoteLike("", e.new)
		text, eol := cutEOL(*line)
		if rest := strings.TrimSpace(text[end:]); rest != "" && !strings.HasPrefix(rest, "#") {
			*line = text[:end] + ", " + entry + text[end:] + eol
			return true
		}
		if eol == "" {
			text += "\n"
		} else {
			text += eol
		}
		*line = text + strings.Repeat(" ", e.key.Column-1) + entry + eol
	case editRemove:
		var end int
		if strings.HasPrefix((*line)[valueAt:], "[") {
			end = strings.Index((*line)[valueAt:], "]")
			if end < 0 || strings.TrimSpace((*line)[valueAt+1:valueAt+end]) != "" {
				return false
			}
			end += valueAt + 1
		} else if end = scalarEnd(*line, valueAt, ""); end < 0 {
			return false
		}
		*line = removeEntry(*line, keyAt, end)
	}
	return true
}

// removeEntry removes the entry between two offsets of a line. The comment
// of a line left empty stays, on a line of its own.
func removeEntry(line string, from, to int) string {
	text, eol := cutEOL(line)
	before, after := text[:from], text[to:]
	if rest := strings.TrimLeft(after, " \t"); strings.HasPrefix(rest, ",") {
		after = strings.TrimLeft(rest[1:], " \t")
	} else if b := strings.TrimRight(before, " \t"); strings.HasSuffix(b, ",") {
		before = strings.TrimSuffix(b, ",")
	}
	if strings.TrimSpace(before) != "" {
		return before + after + eol
	}
	if after = strings.TrimLeft(after, " \t"); after == "" {
		return ""
	}
	return before + after + eol
}

// cutEOL splits a line from its line ending.
func cutEOL(line string) (text, eol string) {
	text = strings.TrimRight(line, "\r\n")
	return text, line[len(text):]
}

// runeOffset returns the byte offset of a column (counted from 1, in
// characters), or -1 when the line is shorter.
func runeOffset(line string, column int) int {
	if column < 1 {
		return -1
	}
	n := 1
	for i := range line {
		if n == column {
			return i
		}
		n++
	}
	return -1
}

// scalarEnd returns the offset after the scalar that starts at from: a
// quoted one, or the plain text (any plain text without blanks when it is
// ""). It returns -1 when the line holds something else there.
func scalarEnd(line string, from int, plain string) int {
	s := line[from:]
	switch s[0] {
	case '"':
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
			case '"':
				return from + i + 1
			}
		}
		return -1
	case '\'':
		for i := 1; i < len(s); i++ {
			if s[i] != '\'' {
				continue
			}
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			return from + i + 1
		}
		return -1
	case '*', '&', '!', '|', '>', '[', '{', '#':
		return -1
	}
	if plain == "" {
		plain = s
		if i := strings.IndexAny(s, " \t\r\n,]}"); i >= 0 {
			plain = s[:i]
		}
	}
	if !strings.HasPrefix(s, plain) {
		return -1
	}
	end := len(plain)
	if end < len(s) && !strings.ContainsRune(" \t\r\n,]}:", rune(s[end])) {
		return -1
	}
	return from + end
}

var (
	plainScalarRe = regexp.MustCompile(`^[A-Za-z/][A-Za-z0-9_./:@%+-]*$`)
	// plainQuantityRe matches the quantities: 5%, 300/h, 1MiB.
	plainQuantityRe = regexp.MustCompile(`^[0-9.]+(%|/?[A-Za-z]+)$`)
	// reservedScalarRe matches the words YAML 1.1 or 1.2 reads as something
	// else than text.
	reservedScalarRe = regexp.MustCompile(`(?i)^(true|false|null|yes|no|on|off|y|n)$`)
)

// quoteLike writes a scalar with the quotes of the one it replaces; without
// any, it adds them when the text needs them.
func quoteLike(old, s string) string {
	switch {
	case strings.HasPrefix(old, "'"):
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	case strings.HasPrefix(old, `"`):
		return strconv.Quote(s)
	case plainScalarRe.MatchString(s) && !strings.HasSuffix(s, ":") && !reservedScalarRe.MatchString(s),
		plainQuantityRe.MatchString(s):
		return s
	}
	return strconv.Quote(s)
}

// diffContext is the number of unchanged lines around a change in a diff.
const diffContext = 3

// Diff returns the changes as a unified diff, "" when there is none.
func (m *Migration) Diff() string {
	var b strings.Builder
	oldLine, newLine := 1, 1 // the position of line i in both files
	for i := 0; i < len(m.before); {
		if m.before[i] == m.after[i] {
			if m.before[i] != "" {
				oldLine, newLine = oldLine+1, newLine+1
			}
			i++
			continue
		}
		// The hunk goes on while the next change is close enough for the
		// contexts to touch.
		from, to := max(0, i-diffContext), i+1
		for j := i + 1; j < len(m.before) && j <= to+2*diffContext; j++ {
			if m.before[j] != m.after[j] {
				to = j + 1
			}
		}
		end := min(len(m.before), to+diffContext)
		if b.Len() == 0 {
			fmt.Fprintf(&b, "--- %s\n+++ %s\n", m.file, m.file)
		}
		var body strings.Builder
		oldCount, newCount := 0, 0
		write := func(sign, text string, counts ...*int) {
			for l := range strings.Lines(text) {
				body.WriteString(sign + l)
				if !strings.HasSuffix(l, "\n") {
					body.WriteString("\n\\ No newline at end of file\n")
				}
				for _, c := range counts {
					*c++
				}
			}
		}
		for j := from; j < end; j++ {
			if m.before[j] == m.after[j] {
				write(" ", m.before[j], &oldCount, &newCount)
				continue
			}
			if m.appended(j) {
				write(" ", m.before[j], &oldCount, &newCount)
				write("+", m.after[j][len(m.before[j]):], &newCount)
				continue
			}
			// Consecutive changes: the old lines, then the new ones.
			k := j
			for k < end && m.before[k] != m.after[k] && !m.appended(k) {
				write("-", m.before[k], &oldCount)
				k++
			}
			for _, l := range m.after[j:k] {
				write("+", l, &newCount)
			}
			j = k - 1
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n%s", oldLine-(i-from), oldCount, newLine-(i-from), newCount, body.String())
		oldLine += oldCount - (i - from)
		newLine += newCount - (i - from)
		i = end
	}
	return b.String()
}

// appended tells whether line i stays, with new lines after it.
func (m *Migration) appended(i int) bool {
	return strings.HasSuffix(m.before[i], "\n") && strings.HasPrefix(m.after[i], m.before[i])
}
