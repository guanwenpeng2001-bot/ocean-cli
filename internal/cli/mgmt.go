package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/audit"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/client"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/config"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/guardrails"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/output"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/schema"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/skills"
)

func newProfileCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage Ocean Engine developer app profiles & keychain credentials",
	}

	// profile add
	var appID int64
	var appSecret, defAdv, defCC, baseURL string
	var readOnly bool
	addCmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Create or update a profile (stores app_secret in OS Keychain)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if appID <= 0 {
				return app.fail(name, defAdv, output.ErrorDetail{Type: "validation", Message: "--app-id must be a positive integer"}, nil, output.ExitError)
			}
			sec := appSecret
			if sec == "-" {
				b, err := io.ReadAll(os.Stdin)
				if err != nil {
					return app.fail(name, defAdv, output.ErrorDetail{Type: "input", Message: err.Error()}, nil, output.ExitError)
				}
				sec = strings.TrimSpace(string(b))
			}
			if sec == "" {
				return app.fail(name, defAdv, output.ErrorDetail{Type: "validation", Message: "--app-secret is required (pass '-' to read from stdin)"}, nil, output.ExitError)
			}

			cfg, err := config.Load()
			if err != nil {
				return app.fail(name, defAdv, output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}

			secRef := config.SecretKey(name, "app_secret")
			if err := config.SetSecret(secRef.ID, sec); err != nil {
				return app.fail(name, defAdv, output.ErrorDetail{Type: "keychain", Message: err.Error()}, nil, output.ExitError)
			}

			now := time.Now().Format(time.RFC3339)
			g := config.DefaultGuardrails()
			g.ReadOnly = readOnly
			prof := config.Profile{
				Name:                name,
				AppID:               appID,
				BaseURL:             baseURL,
				AppSecret:           secRef,
				AccessToken:         config.SecretKey(name, "access_token"),
				RefreshToken:        config.SecretKey(name, "refresh_token"),
				DefaultAdvertiserID: defAdv,
				DefaultCCAccountID:  defCC,
				Guardrails:          g,
				CreatedAt:           now,
				UpdatedAt:           now,
			}

			replaced := false
			for i := range cfg.Profiles {
				if cfg.Profiles[i].Name == name {
					prof.CreatedAt = cfg.Profiles[i].CreatedAt
					prof.AccessTokenExpiresAt = cfg.Profiles[i].AccessTokenExpiresAt
					prof.RefreshTokenExpiresAt = cfg.Profiles[i].RefreshTokenExpiresAt
					cfg.Profiles[i] = prof
					replaced = true
					break
				}
			}
			if !replaced {
				cfg.Profiles = append(cfg.Profiles, prof)
			}
			if cfg.ActiveProfile == "" {
				cfg.ActiveProfile = name
			}
			if err := config.Save(cfg); err != nil {
				return app.fail(name, defAdv, output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			return app.succeed(name, defAdv, output.SuccessEnvelope{
				Data: map[string]any{
					"profile":        name,
					"app_id":         appID,
					"active":         cfg.ActiveProfile == name,
					"secret_storage": "keychain",
					"guardrails":     prof.Guardrails,
					"next_step":      fmt.Sprintf("ocean auth login --profile %s --no-wait", name),
				},
			})
		},
	}
	addCmd.Flags().Int64Var(&appID, "app-id", 0, "Ocean Engine developer AppID")
	addCmd.Flags().StringVar(&appSecret, "app-secret", "", "Ocean Engine App Secret (or '-' to read from stdin)")
	addCmd.Flags().StringVar(&defAdv, "default-advertiser-id", "", "Default advertiser_id for this profile")
	addCmd.Flags().StringVar(&defCC, "default-cc-account-id", "", "Default Ocean Engine CC / 纵横 organization ID")
	addCmd.Flags().StringVar(&baseURL, "base-url", "", "Custom API base URL (default https://api.oceanengine.com)")
	addCmd.Flags().BoolVar(&readOnly, "read-only", false, "Initialize profile in read-only guardrail mode")

	// profile list
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List configured profiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			var rows []map[string]any
			for _, p := range cfg.Profiles {
				rows = append(rows, map[string]any{
					"name":                  p.Name,
					"active":                p.Name == cfg.ActiveProfile,
					"app_id":                p.AppID,
					"default_advertiser_id": p.DefaultAdvertiserID,
					"read_only":             p.Guardrails.ReadOnly,
					"token_expires_at":      p.AccessTokenExpiresAt,
				})
			}
			return app.succeed(cfg.ActiveProfile, "", output.SuccessEnvelope{
				Data: map[string]any{
					"active_profile": cfg.ActiveProfile,
					"profiles":       rows,
				},
			})
		},
	}

	// profile use
	useCmd := &cobra.Command{
		Use:   "use <name|->",
		Short: "Switch active profile (use '-' to toggle previous profile)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			target := args[0]
			if target == "-" {
				if cfg.PreviousProfile == "" {
					return app.fail("", "", output.ErrorDetail{Type: "config", Message: "no previous profile recorded"}, nil, output.ExitError)
				}
				target = cfg.PreviousProfile
			}
			found := false
			for _, p := range cfg.Profiles {
				if p.Name == target {
					found = true
					break
				}
			}
			if !found {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: fmt.Sprintf("profile %q not found", target)}, nil, output.ExitError)
			}
			if cfg.ActiveProfile != target {
				cfg.PreviousProfile = cfg.ActiveProfile
				cfg.ActiveProfile = target
			}
			if err := config.Save(cfg); err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			return app.succeed(target, "", output.SuccessEnvelope{
				Data: map[string]any{"active_profile": cfg.ActiveProfile, "previous_profile": cfg.PreviousProfile},
			})
		},
	}

	// profile remove
	rmCmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Delete a profile and purge its keychain entries (requires --yes)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := args[0]
			if !app.Yes && !app.DryRun {
				return app.fail(target, "", guardrails.ConfirmationError(
					guardrails.RiskDestructiveWrite,
					"profile remove "+target,
					"Re-run with --yes to permanently delete profile and keychain secrets",
				), nil, output.ExitConfirmGate)
			}
			if app.DryRun {
				return app.succeed(target, "", output.SuccessEnvelope{
					DryRun: true,
					Data:   map[string]any{"action": "remove_profile", "profile": target},
				})
			}
			cfg, err := config.Load()
			if err != nil {
				return app.fail(target, "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			idx := -1
			for i, p := range cfg.Profiles {
				if p.Name == target {
					idx = i
					break
				}
			}
			if idx < 0 {
				return app.fail(target, "", output.ErrorDetail{Type: "config", Message: fmt.Sprintf("profile %q not found", target)}, nil, output.ExitError)
			}
			p := cfg.Profiles[idx]
			config.DeleteSecret(p.AppSecret)
			config.DeleteSecret(p.AccessToken)
			config.DeleteSecret(p.RefreshToken)
			cfg.Profiles = append(cfg.Profiles[:idx], cfg.Profiles[idx+1:]...)
			if cfg.ActiveProfile == target {
				cfg.ActiveProfile = ""
				if len(cfg.Profiles) > 0 {
					cfg.ActiveProfile = cfg.Profiles[0].Name
				}
			}
			if err := config.Save(cfg); err != nil {
				return app.fail(target, "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			return app.succeed(cfg.ActiveProfile, "", output.SuccessEnvelope{
				Data: map[string]any{"removed": target, "active_profile": cfg.ActiveProfile},
			})
		},
	}

	cmd.AddCommand(addCmd, listCmd, useCmd, rmCmd)
	return cmd
}

func newAuthCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "OAuth2 login, auth_code exchange, lock-safe token refresh, and status",
	}

	var redirectURI, state string
	var noWait bool
	loginCmd := &cobra.Command{
		Use:   "login",
		Short: "Generate Ocean Engine OAuth2 authorization URL",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			prof, _, err := cfg.ResolveProfile(app.Profile)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			if state == "" {
				state = fmt.Sprintf("ocean_cli_%d", time.Now().Unix())
			}
			authURL := client.BuildAuthorizeURL(prof.AppID, state, redirectURI)
			return app.succeed(prof.Name, prof.DefaultAdvertiserID, output.SuccessEnvelope{
				Data: map[string]any{
					"profile":       prof.Name,
					"app_id":        prof.AppID,
					"state":         state,
					"authorize_url": authURL,
					"no_wait":       noWait,
					"instructions":  "Open authorize_url in browser, approve advertiser access, copy auth_code from redirect query, then run 'ocean auth exchange --code <auth_code>'",
				},
			})
		},
	}
	loginCmd.Flags().StringVar(&redirectURI, "redirect-uri", "", "Registered OAuth redirect URI")
	loginCmd.Flags().StringVar(&state, "state", "", "Optional OAuth state parameter")
	loginCmd.Flags().BoolVar(&noWait, "no-wait", true, "Emit authorize URL immediately without blocking (agent-friendly)")

	var authCode string
	exchangeCmd := &cobra.Command{
		Use:   "exchange",
		Short: "Exchange OAuth2 auth_code for access_token & refresh_token (saved to OS Keychain)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(authCode) == "" {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--code is required"}, nil, output.ExitError)
			}
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			prof, idx, err := cfg.ResolveProfile(app.Profile)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			secret, err := config.GetSecret(prof.AppSecret)
			if err != nil {
				return app.fail(prof.Name, "", output.ErrorDetail{Type: "keychain", Message: err.Error()}, nil, output.ExitError)
			}
			tok, resp, err := client.ExchangeAuthCode(cmd.Context(), prof.EffectiveBaseURL(), prof.AppID, secret, authCode)
			if err != nil {
				reqID := ""
				if resp != nil {
					reqID = resp.RequestID
				}
				return app.fail(prof.Name, "", output.ErrorDetail{Type: "oauth", RequestID: reqID, Message: err.Error()}, nil, output.ExitError)
			}
			if err := config.SetSecret(prof.AccessToken.ID, tok.AccessToken); err != nil {
				return app.fail(prof.Name, "", output.ErrorDetail{Type: "keychain", Message: err.Error()}, nil, output.ExitError)
			}
			if tok.RefreshToken != "" {
				if err := config.SetSecret(prof.RefreshToken.ID, tok.RefreshToken); err != nil {
					return app.fail(prof.Name, "", output.ErrorDetail{Type: "keychain", Message: err.Error()}, nil, output.ExitError)
				}
			}
			now := time.Now()
			if tok.ExpiresIn > 0 {
				cfg.Profiles[idx].AccessTokenExpiresAt = now.Add(time.Duration(tok.ExpiresIn) * time.Second).Format(time.RFC3339)
			}
			if tok.RefreshTokenExpiresIn > 0 {
				cfg.Profiles[idx].RefreshTokenExpiresAt = now.Add(time.Duration(tok.RefreshTokenExpiresIn) * time.Second).Format(time.RFC3339)
			}
			cfg.Profiles[idx].UpdatedAt = now.Format(time.RFC3339)
			if err := config.Save(cfg); err != nil {
				return app.fail(prof.Name, "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			return app.succeed(prof.Name, prof.DefaultAdvertiserID, output.SuccessEnvelope{
				Data: map[string]any{
					"profile":                  prof.Name,
					"access_token_expires_at":  cfg.Profiles[idx].AccessTokenExpiresAt,
					"refresh_token_expires_at": cfg.Profiles[idx].RefreshTokenExpiresAt,
					"advertiser_ids":           tok.AdvertiserIDs,
				},
				Meta: &output.Meta{RequestID: resp.RequestID},
			})
		},
	}
	exchangeCmd.Flags().StringVar(&authCode, "code", "", "OAuth2 auth_code returned by Ocean Engine callback")

	var force bool
	refreshCmd := &cobra.Command{
		Use:   "refresh",
		Short: "Refresh access_token under cross-process file lock (protects single-use refresh_token)",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			prof, _, err := cfg.ResolveProfile(app.Profile)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			_, reqID, err := client.RefreshTokenLocked(cmd.Context(), prof.Name, force)
			if err != nil {
				return app.fail(prof.Name, "", output.ErrorDetail{Type: "oauth", RequestID: reqID, Message: err.Error()}, nil, output.ExitError)
			}
			freshCfg, _ := config.Load()
			freshProf, _, _ := freshCfg.ResolveProfile(prof.Name)
			return app.succeed(prof.Name, prof.DefaultAdvertiserID, output.SuccessEnvelope{
				Data: map[string]any{
					"profile":                  prof.Name,
					"refreshed":                true,
					"access_token_expires_at":  freshProf.AccessTokenExpiresAt,
					"refresh_token_expires_at": freshProf.RefreshTokenExpiresAt,
				},
				Meta: &output.Meta{RequestID: reqID},
			})
		},
	}
	refreshCmd.Flags().BoolVar(&force, "force", false, "Force refresh even if token is not expiring soon")

	var verify bool
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Check token presence, expiry, and optionally verify against Ocean Engine API",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			prof, _, err := cfg.ResolveProfile(app.Profile)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			_, hasAT := config.GetSecret(prof.AccessToken)
			_, hasRT := config.GetSecret(prof.RefreshToken)
			res := map[string]any{
				"profile":                  prof.Name,
				"app_id":                   prof.AppID,
				"has_access_token":         hasAT == nil,
				"has_refresh_token":        hasRT == nil,
				"access_token_expires_at":  prof.AccessTokenExpiresAt,
				"refresh_token_expires_at": prof.RefreshTokenExpiresAt,
				"expiring_soon":            prof.TokenExpiringSoon(10 * time.Minute),
			}
			if verify {
				rt, err := app.resolveRuntime(cmd.Context(), true)
				if err != nil {
					res["live_verified"] = false
					res["verify_error"] = err.Error()
				} else {
					sec, _ := config.GetSecret(prof.AppSecret)
					resp, err := rt.Client.DoJSON(cmd.Context(), http.MethodGet, "/open_api/oauth2/advertiser/get/", map[string]any{
						"app_id":       prof.AppID,
						"secret":       sec,
						"access_token": rt.Client.AccessToken,
					}, nil)
					if err != nil || resp.Code != 0 {
						res["live_verified"] = false
						if err != nil {
							res["verify_error"] = err.Error()
						} else {
							res["verify_error"] = fmt.Sprintf("code=%d %s", resp.Code, resp.Message)
						}
					} else {
						res["live_verified"] = true
						res["advertisers"] = resp.Data
					}
				}
			}
			return app.succeed(prof.Name, prof.DefaultAdvertiserID, output.SuccessEnvelope{Data: res})
		},
	}
	statusCmd.Flags().BoolVar(&verify, "verify", false, "Make a live read-only call to /open_api/oauth2/advertiser/get/ to verify token")

	cmd.AddCommand(loginCmd, exchangeCmd, refreshCmd, statusCmd)
	return cmd
}

func newConfigCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect configuration and tune per-profile financial guardrails",
	}

	showCmd := &cobra.Command{
		Use:   "show",
		Short: "Show current configuration (secrets redacted)",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			p, _ := config.ConfigPath()
			return app.succeed(cfg.ActiveProfile, "", output.SuccessEnvelope{
				Data: map[string]any{
					"config_path":    p,
					"active_profile": cfg.ActiveProfile,
					"profiles":       cfg.Profiles,
				},
			})
		},
	}

	var readOnly bool
	var defaultCreateStatus, allowAdv string
	var maxBudget, maxIncPct, qps float64
	var maxBatch int
	var clearAllow bool
	gCmd := &cobra.Command{
		Use:   "guardrails",
		Short: "View or update local financial guardrails for the active profile",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			prof, idx, err := cfg.ResolveProfile(app.Profile)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			g := prof.Guardrails
			changed := false
			if cmd.Flags().Changed("read-only") {
				g.ReadOnly = readOnly
				changed = true
			}
			if cmd.Flags().Changed("default-create-status") {
				g.DefaultCreateStatus = strings.ToUpper(strings.TrimSpace(defaultCreateStatus))
				changed = true
			}
			if cmd.Flags().Changed("max-single-budget") {
				g.MaxSingleBudgetCNY = maxBudget
				changed = true
			}
			if cmd.Flags().Changed("max-budget-increase-pct") {
				g.MaxBudgetIncreasePct = maxIncPct
				changed = true
			}
			if cmd.Flags().Changed("max-batch-size") {
				g.MaxBatchSize = maxBatch
				changed = true
			}
			if cmd.Flags().Changed("rate-limit-qps") {
				g.RateLimitQPS = qps
				changed = true
			}
			if clearAllow {
				g.AllowedAdvertiserIDs = nil
				changed = true
			}
			if cmd.Flags().Changed("allow-advertiser") {
				g.AllowedAdvertiserIDs = splitCSV(allowAdv)
				changed = true
			}
			if changed {
				cfg.Profiles[idx].Guardrails = g
				cfg.Profiles[idx].UpdatedAt = time.Now().Format(time.RFC3339)
				if err := config.Save(cfg); err != nil {
					return app.fail(prof.Name, "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
				}
			}
			return app.succeed(prof.Name, prof.DefaultAdvertiserID, output.SuccessEnvelope{
				Data: map[string]any{
					"profile":    prof.Name,
					"updated":    changed,
					"guardrails": g,
				},
			})
		},
	}
	gCmd.Flags().BoolVar(&readOnly, "read-only", false, "Block all write operations")
	gCmd.Flags().StringVar(&defaultCreateStatus, "default-create-status", "DISABLE", "Default operation injected on create (DISABLE or ENABLE)")
	gCmd.Flags().Float64Var(&maxBudget, "max-single-budget", 5000, "Max single budget in CNY")
	gCmd.Flags().Float64Var(&maxIncPct, "max-budget-increase-pct", 50, "Max single-step budget raise percentage")
	gCmd.Flags().IntVar(&maxBatch, "max-batch-size", 20, "Max objects modified in a single command")
	gCmd.Flags().Float64Var(&qps, "rate-limit-qps", 8, "Client-side token bucket QPS cap")
	gCmd.Flags().StringVar(&allowAdv, "allow-advertiser", "", "Comma-separated advertiser_id allowlist")
	gCmd.Flags().BoolVar(&clearAllow, "clear-allowlist", false, "Clear advertiser_id allowlist")

	cmd.AddCommand(showCmd, gCmd)
	return cmd
}

func newAuditCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Inspect immutable local write audit log (~/.ocean-cli/audit.jsonl)",
	}
	var limit int
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List recent audit records (newest first)",
		RunE: func(cmd *cobra.Command, args []string) error {
			records, err := audit.List(limit)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "audit", Message: err.Error()}, nil, output.ExitError)
			}
			return app.succeed("", "", output.SuccessEnvelope{
				Data: map[string]any{"records": records, "count": len(records)},
			})
		},
	}
	listCmd.Flags().IntVar(&limit, "limit", 20, "Max records to return (0 = all)")

	showCmd := &cobra.Command{
		Use:   "show <audit-id>",
		Short: "Show a single audit entry by ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			entry, err := audit.GetByID(args[0])
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "audit", Message: err.Error()}, nil, output.ExitError)
			}
			return app.succeed(entry.Profile, entry.AdvertiserID, output.SuccessEnvelope{Data: entry})
		},
	}
	cmd.AddCommand(listCmd, showCmd)
	return cmd
}

func newWhoamiCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show active profile, app_id, default advertiser_id, and guardrail summary",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			prof, _, err := cfg.ResolveProfile(app.Profile)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
			}
			return app.succeed(prof.Name, prof.DefaultAdvertiserID, output.SuccessEnvelope{
				Data: map[string]any{
					"profile":                  prof.Name,
					"app_id":                   prof.AppID,
					"default_advertiser_id":    prof.DefaultAdvertiserID,
					"default_cc_account_id":    prof.DefaultCCAccountID,
					"base_url":                 prof.EffectiveBaseURL(),
					"access_token_expires_at":  prof.AccessTokenExpiresAt,
					"refresh_token_expires_at": prof.RefreshTokenExpiresAt,
					"guardrails":               prof.Guardrails,
				},
			})
		},
	}
}

func newDoctorCmd(app *App) *cobra.Command {
	var offline bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Run self-diagnostics (config, keychain, embedded schema catalog, skills, optional live check)",
		RunE: func(cmd *cobra.Command, args []string) error {
			checks := []map[string]any{}
			addCheck := func(name, status, detail string) {
				checks = append(checks, map[string]any{"check": name, "status": status, "detail": detail})
			}

			// 1. Embedded schema catalog
			cat, catErr := schema.Load()
			if catErr != nil {
				addCheck("schema_catalog", "fail", catErr.Error())
			} else {
				addCheck("schema_catalog", "pass", fmt.Sprintf("%d AD endpoints, %d models embedded from %s", cat.EndpointCount, cat.ModelCount, cat.SourceSDK))
			}

			// 2. Embedded skills
			skList, skErr := skills.List("")
			if skErr != nil {
				addCheck("embedded_skills", "fail", skErr.Error())
			} else {
				addCheck("embedded_skills", "pass", fmt.Sprintf("%d embedded skills ready", len(skList)))
			}

			// 3. Config & profile
			cfgPath, _ := config.ConfigPath()
			cfg, cfgErr := config.Load()
			if cfgErr != nil {
				addCheck("config", "fail", cfgErr.Error())
			} else if len(cfg.Profiles) == 0 {
				addCheck("config", "warn", fmt.Sprintf("no profiles configured at %s (run 'ocean profile add')", cfgPath))
			} else {
				addCheck("config", "pass", fmt.Sprintf("%d profile(s), active=%s", len(cfg.Profiles), cfg.ActiveProfile))
				if prof, _, pErr := cfg.ResolveProfile(app.Profile); pErr == nil {
					if _, sErr := config.GetSecret(prof.AppSecret); sErr == nil {
						addCheck("keychain_app_secret", "pass", "app_secret readable")
					} else {
						addCheck("keychain_app_secret", "fail", sErr.Error())
					}
					if _, tErr := config.GetSecret(prof.AccessToken); tErr == nil {
						if prof.TokenExpiringSoon(10 * time.Minute) {
							addCheck("access_token", "warn", "access_token present but expired or expiring soon")
						} else {
							addCheck("access_token", "pass", "valid until "+prof.AccessTokenExpiresAt)
						}
					} else {
						addCheck("access_token", "warn", "not authorized yet (run 'ocean auth login' + 'ocean auth exchange')")
					}
					if !offline && !prof.TokenExpiringSoon(0) {
						ctx, cancel := context.WithTimeout(cmd.Context(), 8*time.Second)
						defer cancel()
						if rt, rErr := app.resolveRuntime(ctx, true); rErr == nil {
							sec, _ := config.GetSecret(prof.AppSecret)
							resp, lErr := rt.Client.DoJSON(ctx, http.MethodGet, "/open_api/oauth2/advertiser/get/", map[string]any{
								"app_id":       prof.AppID,
								"secret":       sec,
								"access_token": rt.Client.AccessToken,
							}, nil)
							if lErr != nil {
								addCheck("live_api", "fail", lErr.Error())
							} else if resp.Code != 0 {
								addCheck("live_api", "fail", fmt.Sprintf("code=%d %s", resp.Code, resp.Message))
							} else {
								addCheck("live_api", "pass", "request_id="+resp.RequestID)
							}
						}
					}
				}
			}

			// 4. Audit log path
			auditPath, _ := config.AuditLogPath()
			addCheck("audit_log", "pass", auditPath)

			return app.succeed(app.Profile, app.AdvertiserID, output.SuccessEnvelope{
				Data: map[string]any{
					"version": Version,
					"offline": offline,
					"checks":  checks,
				},
			})
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "Skip live network check against Ocean Engine API")
	return cmd
}
