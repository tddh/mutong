package format

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"text/tabwriter"

	"gopkg.in/yaml.v3"
)

// Print auto-selects output format.
func Print(w io.Writer, format string, data any, color bool) error {
	switch format {
	case "json":
		return PrintJSON(w, data, color)
	case "yaml":
		return PrintYAML(w, data)
	case "md", "markdown":
		return PrintMarkdown(w, data)
	case "table", "":
		return PrintTable(w, data, color)
	default:
		return fmt.Errorf("unknown output format: %s (supported: json, table, md, yaml)", format)
	}
}

// PrintJSON outputs indented JSON.
func PrintJSON(w io.Writer, data any, color bool) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(data)
}

// PrintTable outputs an aligned terminal table using reflection over json tags.
// Non-struct data (maps, scalars) falls back to indented JSON with a note.
func PrintTable(w io.Writer, data any, color bool) error {
	v := reflect.ValueOf(data)
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			_, _ = fmt.Fprintln(w, "(empty result)")
			return nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Slice {
		slice := reflect.MakeSlice(reflect.SliceOf(v.Type()), 1, 1)
		slice.Index(0).Set(v)
		v = slice
	}
	if v.Len() == 0 {
		_, _ = fmt.Fprintln(w, "(empty result)")
		return nil
	}
	elem := v.Index(0)
	for elem.Kind() == reflect.Pointer || elem.Kind() == reflect.Interface {
		if elem.IsNil() {
			break
		}
		elem = elem.Elem()
	}
	if elem.Kind() != reflect.Struct {
		_, _ = fmt.Fprintln(w, "(table format: non-struct data, showing JSON; use -o md for Agent-friendly markdown)")
		return PrintJSON(w, data, color)
	}

	t := elem.Type()
	headers, idxs := tableColumns(t)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	defer func() { _ = tw.Flush() }()
	_, _ = fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for i := range v.Len() {
		row := v.Index(i)
		for row.Kind() == reflect.Pointer || row.Kind() == reflect.Interface {
			if row.IsNil() {
				break
			}
			row = row.Elem()
		}
		cells := make([]string, len(idxs))
		for j, fi := range idxs {
			if row.Kind() == reflect.Struct && fi < row.NumField() {
				cells[j] = formatFieldValue(row.Field(fi).Interface())
			}
		}
		_, _ = fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	return nil
}

// tableColumns returns visible column names (json tag or field name) and field indexes.
func tableColumns(t reflect.Type) ([]string, []int) {
	var headers []string
	var idxs []int
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := f.Tag.Get("json")
		if name == "-" {
			continue
		}
		if idx := strings.Index(name, ","); idx >= 0 {
			name = name[:idx]
		}
		if name == "" {
			name = f.Name
		}
		headers = append(headers, strings.ToUpper(name))
		idxs = append(idxs, i)
	}
	return headers, idxs
}

// PrintMarkdown outputs Markdown table using reflection for headers from json tags.
func PrintMarkdown(w io.Writer, data any) error {
	v := reflect.ValueOf(data)
	if v.Kind() != reflect.Slice {
		// Wrap single struct/pointer in a slice for uniform table rendering
		slice := reflect.MakeSlice(reflect.SliceOf(v.Type()), 1, 1)
		slice.Index(0).Set(v)
		v = slice
	}
	if v.Len() == 0 {
		_, _ = fmt.Fprintln(w, "(empty result)")
		return nil
	}

	elem := v.Index(0)
	t := elem.Type()
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return fmt.Errorf("PrintMarkdown: unsupported element type %s, use -o json for non-struct types", t.Kind())
	}
	var headers []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := f.Tag.Get("json")
		if name == "" || name == "-" {
			name = f.Name
		}
		if idx := strings.Index(name, ","); idx >= 0 {
			name = name[:idx]
		}
		headers = append(headers, name)
	}

	// Header row
	_, _ = fmt.Fprint(w, "|")
	for _, h := range headers {
		_, _ = fmt.Fprintf(w, " %s |", h)
	}
	_, _ = fmt.Fprintln(w)

	// Separator
	_, _ = fmt.Fprint(w, "|")
	for range headers {
		_, _ = fmt.Fprint(w, " --- |")
	}
	_, _ = fmt.Fprintln(w)

	// Data rows
	for i := 0; i < v.Len(); i++ {
		elem := v.Index(i)
		if elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		_, _ = fmt.Fprint(w, "|")
		for j := 0; j < elem.NumField(); j++ {
			val := elem.Field(j).Interface()
			s := formatFieldValue(val)
			_, _ = fmt.Fprintf(w, " %s |", s)
		}
		_, _ = fmt.Fprintln(w)
	}
	return nil
}

func formatFieldValue(v any) string {
	if v == nil {
		return ""
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return ""
		}
		v = rv.Elem().Interface()
	}
	return fmt.Sprint(v)
}

// PrintYAML outputs YAML.
func PrintYAML(w io.Writer, data any) error {
	encoder := yaml.NewEncoder(w)
	encoder.SetIndent(2)
	return encoder.Encode(data)
}
