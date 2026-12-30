package guardrails

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/guanwenpeng2001-bot/ocean-cli/internal/config"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/output"
)

const (
	RiskRead             = "read"
	RiskWrite            = "write"
	RiskSpendWrite       = "spend-write"
	RiskDestructiveWrite = "destructive-write"
)

type CheckOptions struct {
	ConfirmBroadTargeting bool
	ConfirmInfiniteBudget bool
	CurrentBudgetCNY      float64
	SkipBatchLimit        bool
}

type ImpactSummary struct {
	Risk                string   `json:"risk"`
	Action              string   `json:"action"`
	Method              string   `json:"method"`
	Path                string   `json:"path"`
	AdvertiserID        string   `json:"advertiser_id,omitempty"`
	AffectedCount       int      `json:"affected_count,omitempty"`
	MaxBudgetCNY        float64  `json:"max_budget_cny,omitempty"`
	InfiniteBudget      bool     `json:"infinite_budget,omitempty"`
	DefaultStatusInject string   `json:"default_status_injected,omitempty"`
	Warnings            []string `json:"warnings,omitempty"`
	TrapsChecked        []string `json:"traps_checked"`
}

// ValidateRelativePath enforces cwd-relative file paths (blocks absolute paths and '..' traversal),
// matching lark-cli's security model for agent invocations.
func ValidateRelativePath(p string) error {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return fmt.Errorf("file path must not be empty")
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "\\") {
		return fmt.Errorf("absolute path %q is not allowed; use a path relative to the current working directory", p)
	}
	if len(trimmed) >= 2 && trimmed[1] == ':' {
		return fmt.Errorf("drive-qualified path %q is not allowed; use a cwd-relative path", p)
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("path traversal %q ('..') is not allowed; files must stay within the current working directory", p)
	}
	return nil
}

// ApplyDefaultCreateStatus injects operation="DISABLE" on project/create and promotion/create
// when the caller did not specify an operation and guardrails.DefaultCreateStatus is configured.
func ApplyDefaultCreateStatus(g config.Guardrails, path string, body map[string]any) (string, bool) {
	if body == nil || g.DefaultCreateStatus == "" {
		return "", false
	}
	lp := strings.ToLower(path)
	if !strings.Contains(lp, "/project/create") && !strings.Contains(lp, "/promotion/create") {
		return "", false
	}
	if _, hasOp := body["operation"]; hasOp {
		return "", false
	}
	if _, hasOpt := body["opt_status"]; hasOpt {
		return "", false
	}
	body["operation"] = g.DefaultCreateStatus
	return g.DefaultCreateStatus, true
}

// EffectiveRisk computes dynamic risk based on method, path, and actual payload values.
func EffectiveRisk(baseRisk, method, path string, body map[string]any) string {
	if strings.EqualFold(method, "GET") {
		return RiskRead
	}
	lp := strings.ToLower(path)

	if strings.Contains(lp, "/delete") || strings.Contains(lp, "/remove") {
		return RiskDestructiveWrite
	}

	// Infinite budget always requires explicit spend-write confirmation
	if hasInfiniteBudget(body) {
		return RiskSpendWrite
	}

	// Project/Promotion create with explicit DISABLE stays at 'write'; ENABLE is 'spend-write'
	if strings.Contains(lp, "/project/create") || strings.Contains(lp, "/promotion/create") {
		op := strings.ToUpper(getString(body, "operation"))
		if op == "" {
			op = strings.ToUpper(getString(body, "opt_status"))
		}
		if op == "DISABLE" {
			return RiskWrite
		}
		return RiskSpendWrite
	}

	// Status updates: pausing (DISABLE) is safer ('write'); enabling (ENABLE) spends money ('spend-write')
	if strings.Contains(lp, "/status/update") {
		if hasAnyEnableStatus(body) {
			return RiskSpendWrite
		}
		return RiskWrite
	}

	// Budget / bid / roi / fund changes are always spend-write
	for _, kw := range []string{"budget/update", "bid/update", "deepbid/update", "roi_goal/update", "transfer", "recharge"} {
		if strings.Contains(lp, kw) {
			return RiskSpendWrite
		}
	}

	if baseRisk != "" {
		return baseRisk
	}
	return RiskWrite
}

func RequiresConfirmation(risk string) bool {
	return risk == RiskSpendWrite || risk == RiskDestructiveWrite
}

func ConfirmationError(risk, action, hint string) output.ErrorDetail {
	return output.ErrorDetail{
		Type:    "confirmation",
		Subtype: "confirmation_required",
		Risk:    risk,
		Action:  action,
		Message: fmt.Sprintf("operation %q is classified as %s and requires explicit confirmation (--yes)", action, risk),
		Hint:    hint,
	}
}

// CheckAllZeroScheduleTime catches Ocean Engine Trap #1:
// passing 336 '0's in schedule_time does NOT pause delivery — Ocean Engine treats all-0s as 24x7 delivery!
func CheckAllZeroScheduleTime(v any) error {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if strings.EqualFold(k, "schedule_time") {
				if s, ok := val.(string); ok && len(s) >= 24 && strings.Trim(s, "0") == "" {
					return fmt.Errorf("blocked Ocean Engine trap: schedule_time of all '0's (len=%d) does NOT pause delivery — Ocean Engine interprets all-0s as 24x7 full delivery. Use 'ocean project +pause' (status/update DISABLE) instead", len(s))
				}
			}
			if err := CheckAllZeroScheduleTime(val); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range t {
			if err := CheckAllZeroScheduleTime(item); err != nil {
				return err
			}
		}
	}
	return nil
}

// CheckBroadTargetingClear catches Ocean Engine Trap #2:
// on project/update, passing empty array [] or "NONE" inside audience clears targeting to UNLIMITED!
func CheckBroadTargetingClear(path string, body map[string]any, confirmBroad bool) error {
	if confirmBroad || body == nil {
		return nil
	}
	lp := strings.ToLower(path)
	if !strings.Contains(lp, "/project/update") && !strings.Contains(lp, "/audience_package/update") {
		return nil
	}
	aud, ok := body["audience"].(map[string]any)
	if !ok {
		return nil
	}
	var cleared []string
	for k, v := range aud {
		switch tv := v.(type) {
		case []any:
			if len(tv) == 0 {
				cleared = append(cleared, k+"=[]")
			}
		case string:
			if strings.EqualFold(strings.TrimSpace(tv), "NONE") {
				cleared = append(cleared, k+"=\"NONE\"")
			}
		}
	}
	if len(cleared) > 0 {
		return fmt.Errorf("blocked Ocean Engine trap: passing %s inside audience on update clears targeting to UNLIMITED (通投). Omit unchanged fields, or re-run with --confirm-broad-targeting if intentional", strings.Join(cleared, ", "))
	}
	return nil
}

// CheckPolicy validates all local financial guardrails and Ocean Engine traps before any API call.
func CheckPolicy(g config.Guardrails, baseRisk, method, path, advID string, body map[string]any, opts CheckOptions) (*ImpactSummary, *output.ErrorDetail) {
	risk := EffectiveRisk(baseRisk, method, path, body)
	impact := &ImpactSummary{
		Risk:           risk,
		Action:         fmt.Sprintf("%s %s", strings.ToUpper(method), path),
		Method:         strings.ToUpper(method),
		Path:           path,
		AdvertiserID:   advID,
		InfiniteBudget: hasInfiniteBudget(body),
		TrapsChecked:   []string{"read_only", "advertiser_allowlist", "all_zero_schedule_time", "broad_targeting_clear", "budget_cap", "batch_size"},
	}

	// 1. Read-only mode
	if g.ReadOnly && risk != RiskRead {
		return impact, &output.ErrorDetail{
			Type:    "guardrail",
			Subtype: "read_only_mode",
			Risk:    risk,
			Action:  impact.Action,
			Message: "active profile is in read_only mode; write operations are blocked",
			Hint:    "Run 'ocean config guardrails --read-only=false' or switch to a writable profile",
		}
	}

	// 2. Advertiser allowlist
	if len(g.AllowedAdvertiserIDs) > 0 && risk != RiskRead {
		targetAdv := advID
		if targetAdv == "" && body != nil {
			targetAdv = getAnyIDString(body["advertiser_id"])
		}
		if targetAdv != "" && !containsString(g.AllowedAdvertiserIDs, targetAdv) {
			return impact, &output.ErrorDetail{
				Type:    "guardrail",
				Subtype: "advertiser_not_allowed",
				Risk:    risk,
				Action:  impact.Action,
				Message: fmt.Sprintf("advertiser_id %s is not in profile's allowed_advertiser_ids allowlist", targetAdv),
				Hint:    "Add the advertiser ID via 'ocean config guardrails --allow-advertiser <id>' or verify you targeted the right account",
			}
		}
	}

	// 3. Trap #1: all-zero schedule_time
	if err := CheckAllZeroScheduleTime(body); err != nil {
		return impact, &output.ErrorDetail{
			Type:    "guardrail",
			Subtype: "ocean_trap_schedule_time",
			Risk:    risk,
			Action:  impact.Action,
			Message: err.Error(),
			Hint:    "To pause delivery, call 'ocean project +pause --ids <id>' instead of zeroing schedule_time",
		}
	}

	// 4. Trap #2: broad targeting clear on update
	if err := CheckBroadTargetingClear(path, body, opts.ConfirmBroadTargeting); err != nil {
		return impact, &output.ErrorDetail{
			Type:    "guardrail",
			Subtype: "ocean_trap_broad_targeting",
			Risk:    risk,
			Action:  impact.Action,
			Message: err.Error(),
			Hint:    "Remove empty [] / 'NONE' keys from audience, or pass --confirm-broad-targeting",
		}
	}

	// 5. Budget cap & increase percentage checks
	maxBudget := extractMaxBudget(body)
	impact.MaxBudgetCNY = maxBudget
	if risk != RiskRead && g.MaxSingleBudgetCNY > 0 && maxBudget > g.MaxSingleBudgetCNY {
		return impact, &output.ErrorDetail{
			Type:    "guardrail",
			Subtype: "budget_exceeds_limit",
			Risk:    risk,
			Action:  impact.Action,
			Message: fmt.Sprintf("budget %.2f CNY exceeds profile guardrail max_single_budget_cny (%.2f CNY)", maxBudget, g.MaxSingleBudgetCNY),
			Hint:    "Lower the budget or raise the cap with 'ocean config guardrails --max-single-budget <amount>'",
		}
	}
	if risk != RiskRead && opts.CurrentBudgetCNY > 0 && maxBudget > 0 && g.MaxBudgetIncreasePct > 0 {
		maxAllowed := opts.CurrentBudgetCNY * (1.0 + g.MaxBudgetIncreasePct/100.0)
		if maxBudget > maxAllowed {
			pct := ((maxBudget - opts.CurrentBudgetCNY) / opts.CurrentBudgetCNY) * 100.0
			return impact, &output.ErrorDetail{
				Type:    "guardrail",
				Subtype: "budget_increase_pct_exceeded",
				Risk:    risk,
				Action:  impact.Action,
				Message: fmt.Sprintf("budget raise from %.2f to %.2f CNY (+%.1f%%) exceeds max_budget_increase_pct (%.1f%%)", opts.CurrentBudgetCNY, maxBudget, pct, g.MaxBudgetIncreasePct),
				Hint:    "Step the budget up gradually or adjust 'ocean config guardrails --max-budget-increase-pct'",
			}
		}
	}

	if impact.InfiniteBudget {
		impact.Warnings = append(impact.Warnings, "BUDGET_MODE_INFINITE removes daily/total spending cap; verify account-level budget cap before confirming")
	}

	// 6. Batch size guardrail
	count := extractBatchCount(body)
	impact.AffectedCount = count
	if !opts.SkipBatchLimit && risk != RiskRead && g.MaxBatchSize > 0 && count > g.MaxBatchSize {
		return impact, &output.ErrorDetail{
			Type:    "guardrail",
			Subtype: "batch_size_exceeded",
			Risk:    risk,
			Action:  impact.Action,
			Message: fmt.Sprintf("batch affects %d objects, exceeding profile guardrail max_batch_size (%d)", count, g.MaxBatchSize),
			Hint:    "Split into smaller batches or adjust 'ocean config guardrails --max-batch-size <n>'",
		}
	}

	// Warn on promotion/update material list full-overwrite trap
	if strings.Contains(strings.ToLower(path), "/promotion/update") && body != nil {
		if pm, ok := body["promotion_materials"].(map[string]any); ok {
			if _, hasVid := pm["video_material_list"]; hasVid {
				impact.Warnings = append(impact.Warnings, "promotion/update replaces the ENTIRE video_material_list instead of appending; prefer 'ocean promotion +update-materials --append'")
			}
			if _, hasTitle := pm["title_material_list"]; hasTitle {
				impact.Warnings = append(impact.Warnings, "promotion/update replaces the ENTIRE title_material_list instead of appending; prefer 'ocean promotion +update-materials --append'")
			}
		}
	}

	return impact, nil
}

// ChunkStrings splits a slice into chunks of at most cap items (used for Ocean Engine 10-item batch APIs).
func ChunkStrings(items []string, cap int) [][]string {
	if cap <= 0 {
		cap = 10
	}
	var out [][]string
	for i := 0; i < len(items); i += cap {
		end := i + cap
		if end > len(items) {
			end = len(items)
		}
		out = append(out, items[i:end])
	}
	return out
}

type Tile2DBatch struct {
	Targets   []string `json:"target_advertiser_ids"`
	Materials []string `json:"material_ids"`
}

// Tile2D tiles material push requests to satisfy Ocean Engine 2/file/material/bind constraints:
// len(targets) <= maxTargets (50), len(materials) <= maxMaterials (50), and len(targets)*len(materials) <= maxProduct (1000).
func Tile2D(targets, materials []string, maxTargets, maxMaterials, maxProduct int) []Tile2DBatch {
	if maxTargets <= 0 {
		maxTargets = 50
	}
	if maxMaterials <= 0 {
		maxMaterials = 50
	}
	if maxProduct <= 0 {
		maxProduct = 1000
	}
	var batches []Tile2DBatch
	for ti := 0; ti < len(targets); ti += maxTargets {
		tEnd := ti + maxTargets
		if tEnd > len(targets) {
			tEnd = len(targets)
		}
		tSlice := targets[ti:tEnd]
		matStep := maxMaterials
		if len(tSlice) > 0 && maxProduct/len(tSlice) < matStep {
			matStep = maxProduct / len(tSlice)
		}
		if matStep < 1 {
			matStep = 1
		}
		for mi := 0; mi < len(materials); mi += matStep {
			mEnd := mi + matStep
			if mEnd > len(materials) {
				mEnd = len(materials)
			}
			batches = append(batches, Tile2DBatch{
				Targets:   tSlice,
				Materials: materials[mi:mEnd],
			})
		}
	}
	return batches
}

func getString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func getAnyIDString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	default:
		return ""
	}
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if strings.TrimSpace(s) == strings.TrimSpace(target) {
			return true
		}
	}
	return false
}

func hasInfiniteBudget(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if strings.EqualFold(k, "budget_mode") {
				if s, ok := val.(string); ok && strings.EqualFold(s, "BUDGET_MODE_INFINITE") {
					return true
				}
			}
			if hasInfiniteBudget(val) {
				return true
			}
		}
	case []any:
		for _, it := range t {
			if hasInfiniteBudget(it) {
				return true
			}
		}
	}
	return false
}

func hasAnyEnableStatus(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if strings.EqualFold(k, "opt_status") || strings.EqualFold(k, "operation") {
				if s, ok := val.(string); ok && strings.EqualFold(s, "ENABLE") {
					return true
				}
			}
			if hasAnyEnableStatus(val) {
				return true
			}
		}
	case []any:
		for _, it := range t {
			if hasAnyEnableStatus(it) {
				return true
			}
		}
	}
	return false
}

func extractMaxBudget(v any) float64 {
	var maxVal float64
	var walk func(any)
	walk = func(node any) {
		switch t := node.(type) {
		case map[string]any:
			for k, val := range t {
				lk := strings.ToLower(k)
				if lk == "budget" || lk == "total_budget" || lk == "daily_budget" {
					if f, ok := toFloat(val); ok && f > maxVal {
						maxVal = f
					}
				}
				walk(val)
			}
		case []any:
			for _, it := range t {
				walk(it)
			}
		}
	}
	walk(v)
	return maxVal
}

func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(t, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func extractBatchCount(body map[string]any) int {
	if body == nil {
		return 0
	}
	maxLen := 0
	for _, k := range []string{"project_ids", "promotion_ids", "data", "material_ids", "video_ids", "image_ids", "comment_ids", "target_advertiser_ids"} {
		if arr, ok := body[k].([]any); ok && len(arr) > maxLen {
			maxLen = len(arr)
		}
	}
	if maxLen == 0 {
		return 1
	}
	return maxLen
}
