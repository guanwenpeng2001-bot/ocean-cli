package guardrails

import (
	"strings"
	"testing"

	"github.com/guanwenpeng2001-bot/ocean-cli/internal/config"
)

func TestValidateRelativePath(t *testing.T) {
	valid := []string{"payload.json", "./dir/file.json", "sub/a.mp4"}
	for _, p := range valid {
		if err := ValidateRelativePath(p); err != nil {
			t.Errorf("expected %q to be valid, got %v", p, err)
		}
	}
	invalid := []string{"/etc/passwd", `C:\Users\secret.json`, "../escape.json", "a/../../escape.json", ""}
	for _, p := range invalid {
		if err := ValidateRelativePath(p); err == nil {
			t.Errorf("expected %q to be rejected", p)
		}
	}
}

func TestOceanEngineTraps(t *testing.T) {
	g := config.DefaultGuardrails()

	// Trap #1: 336 '0's schedule_time blocked
	allZeros := strings.Repeat("0", 336)
	_, errDetail := CheckPolicy(g, RiskWrite, "POST", "/open_api/v3.0/project/update/", "123", map[string]any{
		"delivery_setting": map[string]any{"schedule_time": allZeros},
	}, CheckOptions{})
	if errDetail == nil || errDetail.Subtype != "ocean_trap_schedule_time" {
		t.Fatalf("expected ocean_trap_schedule_time block, got %+v", errDetail)
	}

	// Trap #2: empty audience [] / "NONE" on project/update blocked unless confirmed
	_, errDetail = CheckPolicy(g, RiskWrite, "POST", "/open_api/v3.0/project/update/", "123", map[string]any{
		"audience": map[string]any{"city": []any{}},
	}, CheckOptions{ConfirmBroadTargeting: false})
	if errDetail == nil || errDetail.Subtype != "ocean_trap_broad_targeting" {
		t.Fatalf("expected ocean_trap_broad_targeting block, got %+v", errDetail)
	}
	_, errDetail = CheckPolicy(g, RiskWrite, "POST", "/open_api/v3.0/project/update/", "123", map[string]any{
		"audience": map[string]any{"city": []any{}},
	}, CheckOptions{ConfirmBroadTargeting: true})
	if errDetail != nil {
		t.Fatalf("expected --confirm-broad-targeting to allow update, got %+v", errDetail)
	}

	// Trap #3: BUDGET_MODE_INFINITE elevates risk to spend-write
	impact, errDetail := CheckPolicy(g, RiskWrite, "POST", "/open_api/v3.0/project/create/", "123", map[string]any{
		"operation":   "DISABLE",
		"budget_mode": "BUDGET_MODE_INFINITE",
	}, CheckOptions{})
	if errDetail != nil {
		t.Fatalf("unexpected policy block: %+v", errDetail)
	}
	if impact.Risk != RiskSpendWrite || !impact.InfiniteBudget {
		t.Fatalf("expected spend-write + InfiniteBudget=true, got %+v", impact)
	}

	// Default create status injection (DISABLE) keeps create at 'write' (not spend-write)
	createBody := map[string]any{"name": "test", "budget": float64(500)}
	injected, ok := ApplyDefaultCreateStatus(g, "/open_api/v3.0/project/create/", createBody)
	if !ok || injected != "DISABLE" || createBody["operation"] != "DISABLE" {
		t.Fatalf("expected operation=DISABLE to be injected, got ok=%v body=%+v", ok, createBody)
	}
	impact, errDetail = CheckPolicy(g, RiskSpendWrite, "POST", "/open_api/v3.0/project/create/", "123", createBody, CheckOptions{})
	if errDetail != nil || impact.Risk != RiskWrite {
		t.Fatalf("expected DISABLE create to downgrade to 'write', got risk=%v err=%+v", impact.Risk, errDetail)
	}
}

func TestFinancialGuardrails(t *testing.T) {
	g := config.DefaultGuardrails()
	g.MaxSingleBudgetCNY = 1000
	g.MaxBudgetIncreasePct = 50
	g.MaxBatchSize = 5
	g.AllowedAdvertiserIDs = []string{"10001"}

	// Budget exceeds cap
	_, errDetail := CheckPolicy(g, RiskSpendWrite, "POST", "/open_api/v3.0/project/budget/update/", "10001", map[string]any{
		"data": []any{map[string]any{"project_id": 1, "budget": float64(2500)}},
	}, CheckOptions{})
	if errDetail == nil || errDetail.Subtype != "budget_exceeds_limit" {
		t.Fatalf("expected budget_exceeds_limit, got %+v", errDetail)
	}

	// Budget increase pct exceeded (500 -> 900 = +80% > 50%)
	_, errDetail = CheckPolicy(g, RiskSpendWrite, "POST", "/open_api/v3.0/project/budget/update/", "10001", map[string]any{
		"data": []any{map[string]any{"project_id": 1, "budget": float64(900)}},
	}, CheckOptions{CurrentBudgetCNY: 500})
	if errDetail == nil || errDetail.Subtype != "budget_increase_pct_exceeded" {
		t.Fatalf("expected budget_increase_pct_exceeded, got %+v", errDetail)
	}

	// Advertiser not in allowlist
	_, errDetail = CheckPolicy(g, RiskWrite, "POST", "/open_api/v3.0/project/status/update/", "99999", map[string]any{
		"data": []any{map[string]any{"project_id": 1, "opt_status": "DISABLE"}},
	}, CheckOptions{})
	if errDetail == nil || errDetail.Subtype != "advertiser_not_allowed" {
		t.Fatalf("expected advertiser_not_allowed, got %+v", errDetail)
	}

	// Read-only mode blocks writes, allows GET
	g.ReadOnly = true
	_, errDetail = CheckPolicy(g, RiskWrite, "POST", "/open_api/v3.0/project/status/update/", "10001", map[string]any{}, CheckOptions{})
	if errDetail == nil || errDetail.Subtype != "read_only_mode" {
		t.Fatalf("expected read_only_mode, got %+v", errDetail)
	}
	_, errDetail = CheckPolicy(g, RiskRead, "GET", "/open_api/v3.0/project/list/", "10001", nil, CheckOptions{})
	if errDetail != nil {
		t.Fatalf("expected GET to pass in read_only mode, got %+v", errDetail)
	}
}

func TestTile2DConstraints(t *testing.T) {
	targets := make([]string, 25)
	for i := range targets {
		targets[i] = "adv"
	}
	mats := make([]string, 120)
	for i := range mats {
		mats[i] = "vid"
	}
	batches := Tile2D(targets, mats, 50, 50, 1000)
	if len(batches) != 3 { // 25 * 40 = 1000 per tile -> 120/40 = 3 tiles
		t.Fatalf("expected 3 tiles for 25x120, got %d", len(batches))
	}
	totalPairs := 0
	for i, b := range batches {
		if len(b.Targets) > 50 || len(b.Materials) > 50 || len(b.Targets)*len(b.Materials) > 1000 {
			t.Fatalf("tile %d violated constraints: %dx%d", i, len(b.Targets), len(b.Materials))
		}
		totalPairs += len(b.Targets) * len(b.Materials)
	}
	if totalPairs != 25*120 {
		t.Fatalf("expected %d total target-material pairs, got %d", 25*120, totalPairs)
	}
}
