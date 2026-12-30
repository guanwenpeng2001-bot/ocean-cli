package audit

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/guanwenpeng2001-bot/ocean-cli/internal/config"
)

type Entry struct {
	ID             string `json:"id"`
	Timestamp      string `json:"timestamp"`
	Profile        string `json:"profile"`
	AdvertiserID   string `json:"advertiser_id,omitempty"`
	Command        string `json:"command"`
	Method         string `json:"method"`
	Path           string `json:"path"`
	Risk           string `json:"risk"`
	DryRun         bool   `json:"dry_run,omitempty"`
	RequestID      string `json:"request_id,omitempty"`
	OK             bool   `json:"ok"`
	ExitCode       int    `json:"exit_code"`
	BeforeSnapshot any    `json:"before_snapshot,omitempty"`
	PayloadSummary any    `json:"payload_summary,omitempty"`
	ErrorMessage   string `json:"error_message,omitempty"`
}

func Append(e Entry) error {
	p, err := config.AuditLogPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if e.ID == "" {
		e.ID = fmt.Sprintf("aud_%d", time.Now().UnixNano())
	}
	if e.Timestamp == "" {
		e.Timestamp = time.Now().Format(time.RFC3339)
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

func List(limit int) ([]Entry, error) {
	p, err := config.AuditLogPath()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var all []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err == nil {
			all = append(all, e)
		}
	}
	if limit > 0 && len(all) > limit {
		all = all[len(all)-limit:]
	}
	// Reverse to show newest first
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	return all, sc.Err()
}

func GetByID(id string) (*Entry, error) {
	entries, err := List(0)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].ID == id {
			return &entries[i], nil
		}
	}
	return nil, fmt.Errorf("audit entry %q not found", id)
}
