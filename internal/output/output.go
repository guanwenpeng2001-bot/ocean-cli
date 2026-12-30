package output

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/itchyny/gojq"
)

// Exit codes modeled on lark-cli + partial-failure extension for batch ad APIs.
const (
	ExitOK           = 0
	ExitError        = 1
	ExitPartialFail  = 2
	ExitConfirmGate  = 10
)

type Options struct {
	Format       string // json | pretty | table | ndjson | csv
	JQ           string
	Profile      string
	AdvertiserID string
}

type Meta struct {
	RequestID string         `json:"request_id,omitempty"`
	Count     *int           `json:"count,omitempty"`
	PageInfo  map[string]any `json:"page_info,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
}

type SuccessEnvelope struct {
	OK             bool           `json:"ok"`
	Profile        string         `json:"profile,omitempty"`
	AdvertiserID   string         `json:"advertiser_id,omitempty"`
	DryRun         bool           `json:"dry_run,omitempty"`
	PartialSuccess bool           `json:"partial_success,omitempty"`
	Data           any            `json:"data"`
	Meta           *Meta          `json:"meta,omitempty"`
	Impact         any            `json:"impact,omitempty"`
	Notice         map[string]any `json:"_notice,omitempty"`
}

type ErrorDetail struct {
	Type      string   `json:"type"`
	Subtype   string   `json:"subtype,omitempty"`
	Code      int      `json:"code,omitempty"`
	RequestID string   `json:"request_id,omitempty"`
	Risk      string   `json:"risk,omitempty"`
	Action    string   `json:"action,omitempty"`
	Message   string   `json:"message"`
	Hint      string   `json:"hint,omitempty"`
	Fields    []string `json:"fields,omitempty"`
}

type ErrorEnvelope struct {
	OK           bool        `json:"ok"`
	Profile      string      `json:"profile,omitempty"`
	AdvertiserID string      `json:"advertiser_id,omitempty"`
	Error        ErrorDetail `json:"error"`
	Impact       any         `json:"impact,omitempty"`
}

// WriteSuccess emits normalized JSON (or formatted output) to stdout.
func WriteSuccess(w io.Writer, opts Options, env SuccessEnvelope) error {
	env.OK = true
	if env.Profile == "" {
		env.Profile = opts.Profile
	}
	if env.AdvertiserID == "" {
		env.AdvertiserID = opts.AdvertiserID
	}

	var payload any = env
	if opts.JQ != "" {
		filtered, err := applyJQ(env, opts.JQ)
		if err != nil {
			return fmt.Errorf("jq filter failed: %w", err)
		}
		payload = filtered
	}

	switch strings.ToLower(opts.Format) {
	case "", "json":
		return encodeJSON(w, payload, false)
	case "pretty":
		return encodeJSON(w, payload, true)
	case "ndjson":
		return encodeNDJSON(w, payload)
	case "table":
		return encodeTable(w, payload)
	case "csv":
		return encodeCSV(w, payload)
	default:
		return fmt.Errorf("unsupported format %q (allowed: json, pretty, table, ndjson, csv)", opts.Format)
	}
}

// WriteError emits structured error envelope to stderr and returns exitCode.
func WriteError(w io.Writer, opts Options, detail ErrorDetail, impact any, exitCode int) int {
	env := ErrorEnvelope{
		OK:           false,
		Profile:      opts.Profile,
		AdvertiserID: opts.AdvertiserID,
		Error:        detail,
		Impact:       impact,
	}
	_ = encodeJSON(w, env, true)
	return exitCode
}

// EmitErrorAndExit writes to os.Stderr and exits with the given exit code.
func EmitErrorAndExit(opts Options, detail ErrorDetail, impact any, exitCode int) {
	os.Exit(WriteError(os.Stderr, opts, detail, impact, exitCode))
}

func encodeJSON(w io.Writer, v any, pretty bool) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}

func toGeneric(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func applyJQ(v any, expr string) (any, error) {
	q, err := gojq.Parse(expr)
	if err != nil {
		return nil, err
	}
	raw, err := toGeneric(v)
	if err != nil {
		return nil, err
	}
	iter := q.Run(raw)
	var results []any
	for {
		val, ok := iter.Next()
		if !ok {
			break
		}
		if err, isErr := val.(error); isErr {
			return nil, err
		}
		results = append(results, val)
	}
	if len(results) == 1 {
		return results[0], nil
	}
	return results, nil
}

func extractRows(v any) ([]map[string]any, bool) {
	raw, err := toGeneric(v)
	if err != nil {
		return nil, false
	}
	if m, ok := raw.(map[string]any); ok {
		if d, ok := m["data"]; ok {
			raw = d
		}
	}
	if m, ok := raw.(map[string]any); ok {
		for _, k := range []string{"list", "items", "endpoints", "skills", "profiles", "records"} {
			if arr, ok := m[k].([]any); ok {
				raw = arr
				break
			}
		}
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	var rows []map[string]any
	for _, it := range arr {
		if row, ok := it.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	return rows, len(rows) > 0
}

func encodeNDJSON(w io.Writer, v any) error {
	if rows, ok := extractRows(v); ok {
		for _, r := range rows {
			if err := encodeJSON(w, r, false); err != nil {
				return err
			}
		}
		return nil
	}
	return encodeJSON(w, v, false)
}

func encodeTable(w io.Writer, v any) error {
	rows, ok := extractRows(v)
	if !ok {
		return encodeJSON(w, v, true)
	}
	cols := collectColumns(rows)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(cols, "\t"))
	seps := make([]string, len(cols))
	for i, c := range cols {
		seps[i] = strings.Repeat("-", len(c))
	}
	fmt.Fprintln(tw, strings.Join(seps, "\t"))
	for _, r := range rows {
		vals := make([]string, len(cols))
		for i, c := range cols {
			vals[i] = formatCell(r[c])
		}
		fmt.Fprintln(tw, strings.Join(vals, "\t"))
	}
	return tw.Flush()
}

func encodeCSV(w io.Writer, v any) error {
	rows, ok := extractRows(v)
	if !ok {
		return encodeJSON(w, v, false)
	}
	cols := collectColumns(rows)
	cw := csv.NewWriter(w)
	if err := cw.Write(cols); err != nil {
		return err
	}
	for _, r := range rows {
		rec := make([]string, len(cols))
		for i, c := range cols {
			rec[i] = formatCell(r[c])
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func collectColumns(rows []map[string]any) []string {
	seen := map[string]bool{}
	var cols []string
	// Preferred leading columns when present
	priority := []string{"id", "domain", "method", "path", "risk", "advertiser_id", "project_id", "promotion_id", "name", "status", "description"}
	for _, p := range priority {
		for _, r := range rows {
			if _, ok := r[p]; ok && !seen[p] {
				seen[p] = true
				cols = append(cols, p)
			}
		}
	}
	var rest []string
	for _, r := range rows {
		for k := range r {
			if !seen[k] {
				seen[k] = true
				rest = append(rest, k)
			}
		}
	}
	sort.Strings(rest)
	return append(cols, rest...)
}

func formatCell(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		if len(t) > 72 {
			return t[:69] + "..."
		}
		return t
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		b, _ := json.Marshal(t)
		s := string(b)
		if len(s) > 72 {
			return s[:69] + "..."
		}
		return s
	}
}
