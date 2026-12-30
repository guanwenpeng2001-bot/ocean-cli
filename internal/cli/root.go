package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/audit"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/client"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/config"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/guardrails"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/output"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/schema"
)

const Version = "0.1.0"

// ExitError signals a specific process exit code after output has already been emitted.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("exit status %d", e.Code)
}

type App struct {
	Profile               string
	AdvertiserID          string
	Format                string
	JQ                    string
	DryRun                bool
	Yes                   bool
	ConfirmBroadTargeting bool
	Stdout                io.Writer
	Stderr                io.Writer
}

func NewApp() *App {
	return &App{
		Format: "json",
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
}

func (a *App) OutputOptions(profName, advID string) output.Options {
	return output.Options{
		Format:       a.Format,
		JQ:           a.JQ,
		Profile:      profName,
		AdvertiserID: advID,
	}
}

func (a *App) fail(profName, advID string, detail output.ErrorDetail, impact any, code int) error {
	output.WriteError(a.Stderr, a.OutputOptions(profName, advID), detail, impact, code)
	return &ExitError{Code: code}
}

func (a *App) succeed(profName, advID string, env output.SuccessEnvelope) error {
	if err := output.WriteSuccess(a.Stdout, a.OutputOptions(profName, advID), env); err != nil {
		return a.fail(profName, advID, output.ErrorDetail{
			Type:    "output",
			Message: err.Error(),
		}, nil, output.ExitError)
	}
	return nil
}

func NewRootCmd(app *App) *cobra.Command {
	if app == nil {
		app = NewApp()
	}
	cmd := &cobra.Command{
		Use:   "ocean",
		Short: "Agent-first CLI for Ocean Engine (巨量引擎) Marketing API v3.0 & v2",
		Long: `ocean-cli — Agent-first CLI for Ocean Engine (巨量引擎) Marketing API v3.0 & v2.

AGENT QUICKSTART:
  1. Read embedded operating rules:      ocean skills read ocean-shared
  2. Discover any of 386 AD endpoints:   ocean schema --domain project
  3. Inspect exact fields & enums:       ocean schema project.create.v3.0
  4. Preview spend writes safely:        ocean project +set-budget --ids 123 --budget 500 --dry-run
  5. Confirm after reviewing impact:     ocean project +set-budget --ids 123 --budget 500 --yes

EXIT CODES:
  0   Full success (or dry-run preview)
  1   Fatal error, API error, or local guardrail block
  2   Partial batch failure (inspect data.failed; retry only failed IDs)
  10  Confirmation required (spend-write / destructive-write without --yes)

EXAMPLES:
  # Tier 1 (+shortcuts): high-frequency workflows with auto-chunking & safety defaults
  ocean project +list --advertiser-id 123456 --format table
  ocean material +upload-video --advertiser-id 123456 --file ./promo.mp4
  ocean report +daily --advertiser-id 123456 --start 2026-12-23 --end 2026-12-30 --format csv

  # Tier 2 (typed domain call): invoke any of the 386 embedded SDK endpoints
  ocean asset call tools.event.all_assets.list.2 --params '{"advertiser_id": 123456}'

  # Tier 3 (raw escape hatch): direct Open API request with guardrails & audit logging
  ocean api GET /open_api/v3.0/project/list/ --params '{"advertiser_id": 123456}'`,
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	pf := cmd.PersistentFlags()
	pf.StringVarP(&app.Profile, "profile", "p", "", "Profile name (overrides active_profile and OCEAN_CLI_PROFILE)")
	pf.StringVarP(&app.AdvertiserID, "advertiser-id", "a", "", "Target Ocean Engine advertiser_id (overrides profile default)")
	pf.StringVarP(&app.Format, "format", "f", "json", "Output format: json, pretty, table, ndjson, csv")
	pf.StringVarP(&app.JQ, "jq", "q", "", "Built-in gojq filter expression applied to JSON output")
	pf.BoolVar(&app.DryRun, "dry-run", false, "Validate guardrails and preview execution plan without calling live write APIs")
	pf.BoolVarP(&app.Yes, "yes", "y", false, "Explicitly confirm spend-write or destructive-write operations (clears Exit Code 10)")
	pf.BoolVar(&app.ConfirmBroadTargeting, "confirm-broad-targeting", false, "Explicitly allow clearing audience fields ([] or 'NONE') to UNLIMITED on update")

	// Core management & introspection
	cmd.AddCommand(
		newProfileCmd(app),
		newAuthCmd(app),
		newConfigCmd(app),
		newAuditCmd(app),
		newWhoamiCmd(app),
		newDoctorCmd(app),
		newSchemaCmd(app),
		newSkillsCmd(app),
		newAPICmd(app),
	)

	// 10 AD business domains
	registerDomainCommands(cmd, app)

	return cmd
}

// Execute runs the CLI and returns the desired process exit code.
func Execute() int {
	app := NewApp()
	cmd := NewRootCmd(app)
	err := cmd.Execute()
	if err == nil {
		return output.ExitOK
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr.Code
	}
	output.WriteError(app.Stderr, app.OutputOptions(app.Profile, app.AdvertiserID), output.ErrorDetail{
		Type:    "cli",
		Message: err.Error(),
	}, nil, output.ExitError)
	return output.ExitError
}

// loadJSONInput parses inline JSON, @relative/path.json (cwd-relative), or '-' (stdin) using json.Number.
func loadJSONInput(raw string) (any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var data []byte
	var err error
	if raw == "-" {
		data, err = io.ReadAll(os.Stdin)
		if err != nil {
			return nil, fmt.Errorf("read stdin: %w", err)
		}
	} else if strings.HasPrefix(raw, "@") {
		p := strings.TrimPrefix(raw, "@")
		if err := guardrails.ValidateRelativePath(p); err != nil {
			return nil, err
		}
		data, err = os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
	} else {
		data = []byte(raw)
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("invalid JSON input: %w", err)
	}
	return out, nil
}

func loadJSONMap(raw string) (map[string]any, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}
	v, err := loadJSONInput(raw)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected JSON object, got %T", v)
	}
	return m, nil
}

func parseIDValue(id string) any {
	id = strings.TrimSpace(id)
	if n, err := strconv.ParseInt(id, 10, 64); err == nil {
		return n
	}
	return id
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

type runtimeCtx struct {
	Cfg        *config.Config
	Profile    *config.Profile
	ProfileIdx int
	AdvID      string
	Client     *client.Client
}

func (a *App) resolveRuntime(ctx context.Context, requireAuth bool) (*runtimeCtx, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	prof, idx, err := cfg.ResolveProfile(a.Profile)
	if err != nil {
		if !requireAuth {
			// Allow dry-run / offline policy preview using default guardrails when no profile is configured yet
			def := config.Profile{
				Name:       a.Profile,
				BaseURL:    config.DefaultBaseURL,
				Guardrails: config.DefaultGuardrails(),
			}
			return &runtimeCtx{
				Cfg:        cfg,
				Profile:    &def,
				ProfileIdx: -1,
				AdvID:      a.AdvertiserID,
				Client:     client.New(def.EffectiveBaseURL(), "", def.Guardrails.RateLimitQPS),
			}, nil
		}
		return nil, err
	}

	advID := a.AdvertiserID
	if advID == "" {
		advID = prof.DefaultAdvertiserID
	}

	var token string
	if requireAuth {
		if envTok := os.Getenv("OCEAN_CLI_ACCESS_TOKEN"); envTok != "" {
			token = envTok
		} else {
			if prof.TokenExpiringSoon(10 * time.Minute) {
				if _, _, refErr := client.RefreshTokenLocked(ctx, prof.Name, false); refErr == nil {
					if freshCfg, lErr := config.Load(); lErr == nil {
						if fp, fIdx, rErr := freshCfg.ResolveProfile(prof.Name); rErr == nil {
							cfg, prof, idx = freshCfg, fp, fIdx
						}
					}
				}
			}
			tok, tokErr := config.GetSecret(prof.AccessToken)
			if tokErr != nil || tok == "" {
				return nil, fmt.Errorf("no access_token available for profile %q; run 'ocean auth login' + 'ocean auth exchange --code ...' first", prof.Name)
			}
			token = tok
		}
	}

	return &runtimeCtx{
		Cfg:        cfg,
		Profile:    prof,
		ProfileIdx: idx,
		AdvID:      advID,
		Client:     client.New(prof.EffectiveBaseURL(), token, prof.Guardrails.RateLimitQPS),
	}, nil
}

type execRequest struct {
	CommandName      string
	Method           string
	Path             string
	BaseRisk         string
	Query            map[string]any
	Body             map[string]any
	PageAll          bool
	PageLimit        int
	PageDelay        time.Duration
	CurrentBudgetCNY float64
	SkipAdvInject    bool
	SkipBatchLimit   bool
}

func (a *App) executeEndpoint(ctx context.Context, req execRequest) error {
	// Resolve catalog metadata for risk classification
	if cat, err := schema.Load(); err == nil {
		if ep := cat.LookupByPath(req.Path); ep != nil {
			if req.Method == "" {
				req.Method = ep.Method
			}
			if req.BaseRisk == "" {
				req.BaseRisk = ep.Risk
			}
		}
	}
	if req.Method == "" {
		req.Method = http.MethodGet
	}
	normPath := client.NormalizeAPIPath(req.Path)

	// Load profile (without requiring live auth yet so dry-run & guardrails work offline)
	rt, err := a.resolveRuntime(ctx, false)
	if err != nil {
		return a.fail(a.Profile, a.AdvertiserID, output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
	}
	profName := rt.Profile.Name
	advID := rt.AdvID

	// Auto-inject advertiser_id if omitted by caller
	if !req.SkipAdvInject && advID != "" {
		if strings.EqualFold(req.Method, http.MethodGet) {
			if req.Query == nil {
				req.Query = map[string]any{}
			}
			if _, ok := req.Query["advertiser_id"]; !ok {
				req.Query["advertiser_id"] = advID
			}
		} else {
			if req.Body == nil {
				req.Body = map[string]any{}
			}
			if _, ok := req.Body["advertiser_id"]; !ok {
				req.Body["advertiser_id"] = parseIDValue(advID)
			}
		}
	}

	// Default create status injection (DISABLE)
	injectedStatus, didInject := guardrails.ApplyDefaultCreateStatus(rt.Profile.Guardrails, normPath, req.Body)

	// Evaluate local guardrails and Ocean Engine traps
	impact, policyErr := guardrails.CheckPolicy(
		rt.Profile.Guardrails,
		req.BaseRisk,
		req.Method,
		normPath,
		advID,
		req.Body,
		guardrails.CheckOptions{
			ConfirmBroadTargeting: a.ConfirmBroadTargeting,
			CurrentBudgetCNY:      req.CurrentBudgetCNY,
			SkipBatchLimit:        req.SkipBatchLimit,
		},
	)
	if didInject && impact != nil {
		impact.DefaultStatusInject = injectedStatus
	}

	if policyErr != nil {
		_ = audit.Append(audit.Entry{
			Profile:        profName,
			AdvertiserID:   advID,
			Command:        req.CommandName,
			Method:         req.Method,
			Path:           normPath,
			Risk:           policyErr.Risk,
			DryRun:         a.DryRun,
			OK:             false,
			ExitCode:       output.ExitError,
			PayloadSummary: req.Body,
			ErrorMessage:   policyErr.Message,
		})
		return a.fail(profName, advID, *policyErr, impact, output.ExitError)
	}

	// Dry-run ALWAYS returns exit 0 with full preview + impact (never Exit 10)
	if a.DryRun {
		plan := map[string]any{
			"method":        strings.ToUpper(req.Method),
			"url":           rt.Profile.EffectiveBaseURL() + normPath,
			"query":         req.Query,
			"body":          req.Body,
			"would_confirm": guardrails.RequiresConfirmation(impact.Risk),
		}
		_ = audit.Append(audit.Entry{
			Profile:        profName,
			AdvertiserID:   advID,
			Command:        req.CommandName,
			Method:         req.Method,
			Path:           normPath,
			Risk:           impact.Risk,
			DryRun:         true,
			OK:             true,
			ExitCode:       output.ExitOK,
			PayloadSummary: req.Body,
		})
		return a.succeed(profName, advID, output.SuccessEnvelope{
			DryRun: true,
			Data:   plan,
			Impact: impact,
		})
	}

	// Confirmation gate (Exit Code 10) for spend-write / destructive-write without --yes
	if guardrails.RequiresConfirmation(impact.Risk) && !a.Yes {
		hint := fmt.Sprintf("Preview with --dry-run, then re-run with --yes to confirm %s", impact.Action)
		cErr := guardrails.ConfirmationError(impact.Risk, impact.Action, hint)
		_ = audit.Append(audit.Entry{
			Profile:        profName,
			AdvertiserID:   advID,
			Command:        req.CommandName,
			Method:         req.Method,
			Path:           normPath,
			Risk:           impact.Risk,
			OK:             false,
			ExitCode:       output.ExitConfirmGate,
			PayloadSummary: req.Body,
			ErrorMessage:   cErr.Message,
		})
		return a.fail(profName, advID, cErr, impact, output.ExitConfirmGate)
	}

	// Acquire live authenticated client now
	rtAuth, err := a.resolveRuntime(ctx, true)
	if err != nil {
		return a.fail(profName, advID, output.ErrorDetail{
			Type:    "auth",
			Message: err.Error(),
			Hint:    "Run 'ocean profile add' and 'ocean auth login' + 'ocean auth exchange --code ...'",
		}, impact, output.ExitError)
	}

	// Per-advertiser write lock for mutating requests
	if !strings.EqualFold(req.Method, http.MethodGet) && advID != "" {
		lock, lErr := config.AcquireLock("adv_write_"+advID, 15*time.Second)
		if lErr == nil {
			defer lock.Release()
		}
	}

	// Paginated GET
	if req.PageAll && strings.EqualFold(req.Method, http.MethodGet) {
		data, reqID, truncated, err := rtAuth.Client.FetchAllPages(ctx, normPath, req.Query, req.PageLimit, req.PageDelay)
		if err != nil {
			return a.fail(profName, advID, output.ErrorDetail{
				Type:      "api",
				RequestID: reqID,
				Message:   err.Error(),
			}, nil, output.ExitError)
		}
		return a.succeed(profName, advID, output.SuccessEnvelope{
			Data: data,
			Meta: &output.Meta{
				RequestID: reqID,
				Truncated: truncated,
			},
		})
	}

	// Execute single JSON API call
	resp, err := rtAuth.Client.DoJSON(ctx, req.Method, normPath, req.Query, req.Body)
	if err != nil {
		_ = audit.Append(audit.Entry{
			Profile:      profName,
			AdvertiserID: advID,
			Command:      req.CommandName,
			Method:       req.Method,
			Path:         normPath,
			Risk:         impact.Risk,
			OK:           false,
			ExitCode:     output.ExitError,
			ErrorMessage: err.Error(),
		})
		return a.fail(profName, advID, output.ErrorDetail{
			Type:    "network",
			Message: err.Error(),
		}, impact, output.ExitError)
	}

	if resp.Code != 0 {
		_ = audit.Append(audit.Entry{
			Profile:      profName,
			AdvertiserID: advID,
			Command:      req.CommandName,
			Method:       req.Method,
			Path:         normPath,
			Risk:         impact.Risk,
			RequestID:    resp.RequestID,
			OK:           false,
			ExitCode:     output.ExitError,
			ErrorMessage: fmt.Sprintf("code=%d %s", resp.Code, resp.Message),
		})
		return a.fail(profName, advID, output.ErrorDetail{
			Type:      "api",
			Code:      resp.Code,
			RequestID: resp.RequestID,
			Message:   resp.Message,
		}, impact, output.ExitError)
	}

	// Inspect for partial batch failures (Exit Code 2)
	partial := client.ExtractPartialFailures(resp.Data)
	exitCode := output.ExitOK
	if partial.HasPartialErrors {
		exitCode = output.ExitPartialFail
	}

	if !strings.EqualFold(req.Method, http.MethodGet) {
		_ = audit.Append(audit.Entry{
			Profile:        profName,
			AdvertiserID:   advID,
			Command:        req.CommandName,
			Method:         req.Method,
			Path:           normPath,
			Risk:           impact.Risk,
			RequestID:      resp.RequestID,
			OK:             !partial.HasPartialErrors,
			ExitCode:       exitCode,
			PayloadSummary: req.Body,
		})
	}

	env := output.SuccessEnvelope{
		PartialSuccess: partial.HasPartialErrors,
		Data:           resp.Data,
		Meta: &output.Meta{
			RequestID: resp.RequestID,
		},
	}
	if !strings.EqualFold(req.Method, http.MethodGet) {
		env.Impact = impact
	}
	if partial.HasPartialErrors {
		env.Data = map[string]any{
			"raw":       resp.Data,
			"succeeded": partial.Succeeded,
			"failed":    partial.Failed,
		}
	}

	if err := a.succeed(profName, advID, env); err != nil {
		return err
	}
	if exitCode != output.ExitOK {
		return &ExitError{Code: exitCode}
	}
	return nil
}
