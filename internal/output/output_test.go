package output

import (
	"bytes"
	"strings"
	"testing"
)

func TestJQAndFormats(t *testing.T) {
	env := SuccessEnvelope{
		Data: map[string]any{
			"list": []any{
				map[string]any{"id": "101", "name": "proj-a", "status": "DISABLE"},
				map[string]any{"id": "102", "name": "proj-b", "status": "ENABLE"},
			},
		},
	}

	// Built-in gojq filter
	var jqBuf bytes.Buffer
	if err := WriteSuccess(&jqBuf, Options{Format: "json", JQ: ".data.list[0].name"}, env); err != nil {
		t.Fatalf("jq failed: %v", err)
	}
	if strings.TrimSpace(jqBuf.String()) != `"proj-a"` {
		t.Fatalf("unexpected jq output: %s", jqBuf.String())
	}

	// Table format
	var tblBuf bytes.Buffer
	if err := WriteSuccess(&tblBuf, Options{Format: "table"}, env); err != nil {
		t.Fatalf("table failed: %v", err)
	}
	if !strings.Contains(tblBuf.String(), "proj-a") || !strings.Contains(tblBuf.String(), "proj-b") {
		t.Fatalf("unexpected table output:\n%s", tblBuf.String())
	}

	// CSV format
	var csvBuf bytes.Buffer
	if err := WriteSuccess(&csvBuf, Options{Format: "csv"}, env); err != nil {
		t.Fatalf("csv failed: %v", err)
	}
	if !strings.Contains(csvBuf.String(), "101,proj-a,DISABLE") {
		t.Fatalf("unexpected csv output:\n%s", csvBuf.String())
	}
}
