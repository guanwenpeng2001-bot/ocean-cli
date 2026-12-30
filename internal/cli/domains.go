package cli

import (
	"context"
	"fmt"
	"net/http"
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

type domainSpec struct {
	Name  string
	Short string
}

var adDomains = []domainSpec{
	{"account", "Advertiser accounts, CC (纵横) organizations & permissions"},
	{"fund", "Account balance, fund details & daily account budget"},
	{"asset", "Apps, event assets, Gravity Engine tracking URLs & asset sharing"},
	{"material", "Video/image MD5 upload, cross-account 2D push & native anchors"},
	{"audience", "Regions, DMP custom audiences & targeting packages"},
	{"project", "v3.0 Projects (投放项目): create, list, budget, ROI, pause/enable, delete"},
	{"promotion", "v3.0 Promotions (广告): create, list, toggle, materials RMW, reject reasons"},
	{"comment", "Ad comment listing, hiding & negative-comment cleanup"},
	{"report", "Project, promotion, material & custom reporting"},
	{"tools", "Industry, keywords, micro-games, diagnostics & auxiliary tools"},
}

func registerDomainCommands(root *cobra.Command, app *App) {
	cmds := map[string]*cobra.Command{}
	for _, d := range adDomains {
		dc := newDomainCmd(app, d)
		cmds[d.Name] = dc
		root.AddCommand(dc)
	}

	// Register Tier 1 +shortcuts on each domain
	addAccountShortcuts(cmds["account"], app)
	addFundShortcuts(cmds["fund"], app)
	addAssetShortcuts(cmds["asset"], app)
	addMaterialShortcuts(cmds["material"], app)
	addAudienceShortcuts(cmds["audience"], app)
	addProjectShortcuts(cmds["project"], app)
	addPromotionShortcuts(cmds["promotion"], app)
	addCommentShortcuts(cmds["comment"], app)
	addReportShortcuts(cmds["report"], app)
}

func newDomainCmd(app *App, spec domainSpec) *cobra.Command {
	dc := &cobra.Command{
		Use:   spec.Name,
		Short: spec.Short,
	}

	// Tier 2: ocean <domain> list
	dc.AddCommand(&cobra.Command{
		Use:   "list",
		Short: fmt.Sprintf("List all embedded %s Open API endpoints", spec.Name),
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := schema.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "schema", Message: err.Error()}, nil, output.ExitError)
			}
			eps := cat.Filter(spec.Name, "")
			rows := make([]map[string]any, 0, len(eps))
			for _, e := range eps {
				rows = append(rows, map[string]any{
					"id":          e.ID,
					"method":      e.Method,
					"path":        e.Path,
					"risk":        e.Risk,
					"batch_cap":   e.BatchCap,
					"description": e.Description,
				})
			}
			cnt := len(rows)
			return app.succeed("", "", output.SuccessEnvelope{
				Data: map[string]any{"domain": spec.Name, "endpoints": rows},
				Meta: &output.Meta{Count: &cnt},
			})
		},
	})

	// Tier 2: ocean <domain> call <endpoint-id>
	var paramsRaw, dataRaw string
	var pageAll bool
	var pageLimit int
	var pageDelay time.Duration
	callCmd := &cobra.Command{
		Use:   "call <endpoint-id>",
		Short: fmt.Sprintf("Invoke any %s endpoint by ID from 'ocean %s list'", spec.Name, spec.Name),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := schema.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "schema", Message: err.Error()}, nil, output.ExitError)
			}
			ep, candidates := cat.Find(args[0])
			if ep == nil {
				var ids []string
				for _, c := range candidates {
					ids = append(ids, c.ID)
				}
				return app.fail("", "", output.ErrorDetail{
					Type:    "not_found",
					Message: fmt.Sprintf("endpoint %q not found", args[0]),
					Hint:    fmt.Sprintf("Run 'ocean %s list'. Candidates: %v", spec.Name, ids),
				}, nil, output.ExitError)
			}
			query, err := loadJSONMap(paramsRaw)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "input", Message: "--params: " + err.Error()}, nil, output.ExitError)
			}
			body, err := loadJSONMap(dataRaw)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "input", Message: "--data: " + err.Error()}, nil, output.ExitError)
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: spec.Name + " call " + ep.ID,
				Method:      ep.Method,
				Path:        ep.Path,
				BaseRisk:    ep.Risk,
				Query:       query,
				Body:        body,
				PageAll:     pageAll,
				PageLimit:   pageLimit,
				PageDelay:   pageDelay,
			})
		},
	}
	callCmd.Flags().StringVar(&paramsRaw, "params", "", "Query parameters as JSON, @relative/file.json, or '-'")
	callCmd.Flags().StringVar(&dataRaw, "data", "", "JSON body as JSON, @relative/file.json, or '-'")
	callCmd.Flags().BoolVar(&pageAll, "page-all", false, "Auto-paginate GET list endpoints")
	callCmd.Flags().IntVar(&pageLimit, "page-limit", 50, "Max pages when --page-all is set")
	callCmd.Flags().DurationVar(&pageDelay, "page-delay", 150*time.Millisecond, "Delay between pages")
	dc.AddCommand(callCmd)

	return dc
}

// ============================================================================
// Domain 1: account (+list)
// ============================================================================
func addAccountShortcuts(parent *cobra.Command, app *App) {
	var ccAccountID string
	var pageAll bool
	cmd := &cobra.Command{
		Use:   "+list",
		Short: "List authorized advertiser accounts (or CC 纵横 sub-accounts when --cc-account-id is set)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if ccAccountID != "" {
				return app.executeEndpoint(cmd.Context(), execRequest{
					CommandName:   "account +list",
					Method:        http.MethodGet,
					Path:          "/open_api/2/customer_center/advertiser/list/",
					BaseRisk:      guardrails.RiskRead,
					Query:         map[string]any{"cc_account_id": ccAccountID},
					PageAll:       pageAll,
					SkipAdvInject: true,
				})
			}
			rt, err := app.resolveRuntime(cmd.Context(), !app.DryRun)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "auth", Message: err.Error()}, nil, output.ExitError)
			}
			sec, _ := config.GetSecret(rt.Profile.AppSecret)
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "account +list",
				Method:      http.MethodGet,
				Path:        "/open_api/oauth2/advertiser/get/",
				BaseRisk:    guardrails.RiskRead,
				Query: map[string]any{
					"app_id":       rt.Profile.AppID,
					"secret":       sec,
					"access_token": rt.Client.AccessToken,
				},
				SkipAdvInject: true,
			})
		},
	}
	cmd.Flags().StringVar(&ccAccountID, "cc-account-id", "", "Ocean Engine CC / 纵横 organization ID")
	cmd.Flags().BoolVar(&pageAll, "page-all", false, "Fetch all pages")
	parent.AddCommand(cmd)
}

// ============================================================================
// Domain 2: fund (+balance, +set-daily-budget)
// ============================================================================
func addFundShortcuts(parent *cobra.Command, app *App) {
	parent.AddCommand(&cobra.Command{
		Use:   "+balance",
		Short: "Get advertiser cash/grant balance (/open_api/2/advertiser/fund/get/)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "fund +balance",
				Method:      http.MethodGet,
				Path:        "/open_api/2/advertiser/fund/get/",
				BaseRisk:    guardrails.RiskRead,
			})
		},
	})

	var budget float64
	var budgetMode string
	var currentBudget float64
	setBudgetCmd := &cobra.Command{
		Use:   "+set-daily-budget",
		Short: "Set advertiser-level daily budget cap (spend-write, requires --yes)",
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"budget_mode": budgetMode}
			if !strings.EqualFold(budgetMode, "BUDGET_MODE_INFINITE") {
				if budget <= 0 {
					return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--budget must be > 0 unless --budget-mode BUDGET_MODE_INFINITE"}, nil, output.ExitError)
				}
				body["budget"] = budget
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName:      "fund +set-daily-budget",
				Method:           http.MethodPost,
				Path:             "/open_api/2/advertiser/budget/update/",
				BaseRisk:         guardrails.RiskSpendWrite,
				Body:             body,
				CurrentBudgetCNY: currentBudget,
			})
		},
	}
	setBudgetCmd.Flags().Float64Var(&budget, "budget", 0, "Daily budget cap in CNY")
	setBudgetCmd.Flags().StringVar(&budgetMode, "budget-mode", "BUDGET_MODE_DAY", "BUDGET_MODE_DAY or BUDGET_MODE_INFINITE")
	setBudgetCmd.Flags().Float64Var(&currentBudget, "current-budget", 0, "Optional current budget for max_budget_increase_pct guardrail")
	parent.AddCommand(setBudgetCmd)
}

// ============================================================================
// Domain 3: asset (+list-apps, +list-events, +bind-tracking-url, +share-event)
// ============================================================================
func addAssetShortcuts(parent *cobra.Command, app *App) {
	var pageAll bool
	appsCmd := &cobra.Command{
		Use:   "+list-apps",
		Short: "List registered Android/iOS apps in Ocean Engine App Center",
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "asset +list-apps",
				Method:      http.MethodGet,
				Path:        "/open_api/2/tools/app_management/app/get/",
				BaseRisk:    guardrails.RiskRead,
				PageAll:     pageAll,
			})
		},
	}
	appsCmd.Flags().BoolVar(&pageAll, "page-all", false, "Fetch all pages")

	var assetID, assetType string
	eventsCmd := &cobra.Command{
		Use:   "+list-events",
		Short: "List event assets (or inspect events under a specific --asset-id)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if assetID != "" {
				return app.executeEndpoint(cmd.Context(), execRequest{
					CommandName: "asset +list-events",
					Method:      http.MethodGet,
					Path:        "/open_api/2/event_manager/available_events/get/",
					BaseRisk:    guardrails.RiskRead,
					Query:       map[string]any{"asset_id": assetID},
				})
			}
			q := map[string]any{}
			if assetType != "" {
				q["asset_type"] = assetType
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "asset +list-events",
				Method:      http.MethodGet,
				Path:        "/open_api/2/tools/event/all_assets/list/",
				BaseRisk:    guardrails.RiskRead,
				Query:       q,
			})
		},
	}
	eventsCmd.Flags().StringVar(&assetID, "asset-id", "", "Optional asset_id to list available conversion events")
	eventsCmd.Flags().StringVar(&assetType, "asset-type", "APP", "Asset type filter (APP, QUICK_APP, MINI_PROGRAME, etc.)")

	var trackAssetID, actionTrackURL, showTrackURL, downloadURL string
	bindTrackCmd := &cobra.Command{
		Use:   "+bind-tracking-url",
		Short: "Bind Gravity Engine click/impression tracking URLs to an event asset",
		RunE: func(cmd *cobra.Command, args []string) error {
			if trackAssetID == "" || actionTrackURL == "" {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--asset-id and --action-track-url are required"}, nil, output.ExitError)
			}
			body := map[string]any{
				"assets_id":        parseIDValue(trackAssetID),
				"action_track_url": actionTrackURL,
			}
			if showTrackURL != "" {
				body["track_url"] = showTrackURL
			}
			if downloadURL != "" {
				body["download_url"] = downloadURL
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "asset +bind-tracking-url",
				Method:      http.MethodPost,
				Path:        "/open_api/2/event_manager/track_url/create/",
				BaseRisk:    guardrails.RiskWrite,
				Body:        body,
			})
		},
	}
	bindTrackCmd.Flags().StringVar(&trackAssetID, "asset-id", "", "Ocean Engine event asset ID")
	bindTrackCmd.Flags().StringVar(&actionTrackURL, "action-track-url", "", "Click monitoring URL (from Gravity Engine)")
	bindTrackCmd.Flags().StringVar(&showTrackURL, "track-url", "", "Optional impression monitoring URL")
	bindTrackCmd.Flags().StringVar(&downloadURL, "download-url", "", "Optional APK/App download URL")

	var shareAssetID, shareTargets, shareMode string
	shareCmd := &cobra.Command{
		Use:   "+share-event",
		Short: "Share an event asset across advertiser accounts",
		RunE: func(cmd *cobra.Command, args []string) error {
			if shareAssetID == "" || shareTargets == "" {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--asset-id and --targets are required"}, nil, output.ExitError)
			}
			rawTargets := splitCSV(shareTargets)
			targetIDs := make([]any, 0, len(rawTargets))
			for _, t := range rawTargets {
				targetIDs = append(targetIDs, parseIDValue(t))
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "asset +share-event",
				Method:      http.MethodPost,
				Path:        "/open_api/2/event_manager/share/",
				BaseRisk:    guardrails.RiskWrite,
				Body: map[string]any{
					"asset_id":       parseIDValue(shareAssetID),
					"share_mode":     shareMode,
					"advertiser_ids": targetIDs,
				},
			})
		},
	}
	shareCmd.Flags().StringVar(&shareAssetID, "asset-id", "", "Event asset ID to share")
	shareCmd.Flags().StringVar(&shareTargets, "targets", "", "Comma-separated target advertiser IDs")
	shareCmd.Flags().StringVar(&shareMode, "share-mode", "PART", "Share mode (PART or ALL)")

	parent.AddCommand(appsCmd, eventsCmd, bindTrackCmd, shareCmd)
}

// ============================================================================
// Domain 4: material (+upload-video, +push, +list-anchors)
// ============================================================================
func addMaterialShortcuts(parent *cobra.Command, app *App) {
	var filePath, videoURL, filename string
	var asyncMode bool
	uploadCmd := &cobra.Command{
		Use:   "+upload-video",
		Short: "Upload ad video with auto MD5 signature (or --by-url / --async fallback for 10s timeout)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if videoURL != "" {
				apiPath := "/open_api/2/file/video/ad/"
				if asyncMode {
					apiPath = "/open_api/2/file/upload_task/create/"
				}
				body := map[string]any{
					"upload_type": "UPLOAD_BY_URL",
					"video_url":   videoURL,
				}
				if filename != "" {
					body["filename"] = filename
				}
				return app.executeEndpoint(cmd.Context(), execRequest{
					CommandName: "material +upload-video",
					Method:      http.MethodPost,
					Path:        apiPath,
					BaseRisk:    guardrails.RiskWrite,
					Body:        body,
				})
			}
			if filePath == "" {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "provide --file <relative-video-path> or --by-url <url>"}, nil, output.ExitError)
			}
			if err := guardrails.ValidateRelativePath(filePath); err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "security", Message: err.Error()}, nil, output.ExitError)
			}
			md5Hex, sizeBytes, err := client.FileMD5(filePath)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "input", Message: err.Error()}, nil, output.ExitError)
			}
			rt, err := app.resolveRuntime(cmd.Context(), !app.DryRun)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "auth", Message: err.Error()}, nil, output.ExitError)
			}
			if rt.Profile.Guardrails.ReadOnly {
				return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{Type: "guardrail", Subtype: "read_only_mode", Message: "profile is read_only"}, nil, output.ExitError)
			}
			fields := map[string]string{
				"advertiser_id":   rt.AdvID,
				"upload_type":     "UPLOAD_BY_FILE",
				"video_signature": md5Hex,
			}
			if filename != "" {
				fields["filename"] = filename
			}
			if app.DryRun {
				return app.succeed(rt.Profile.Name, rt.AdvID, output.SuccessEnvelope{
					DryRun: true,
					Data: map[string]any{
						"method":          "POST",
						"url":             rt.Profile.EffectiveBaseURL() + "/open_api/2/file/video/ad/",
						"file":            filePath,
						"size_bytes":      sizeBytes,
						"video_signature": md5Hex,
						"fields":          fields,
					},
				})
			}
			resp, err := rt.Client.UploadMultipart(cmd.Context(), "/open_api/2/file/video/ad/", fields, "video_file", filePath)
			if err != nil {
				return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{
					Type:    "network",
					Message: err.Error(),
					Hint:    "If upload hit Ocean Engine's 10-second timeout, re-run with --by-url <url> --async",
				}, nil, output.ExitError)
			}
			if resp.Code != 0 {
				return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{
					Type:      "api",
					Code:      resp.Code,
					RequestID: resp.RequestID,
					Message:   resp.Message,
				}, nil, output.ExitError)
			}
			return app.succeed(rt.Profile.Name, rt.AdvID, output.SuccessEnvelope{
				Data: resp.Data,
				Meta: &output.Meta{RequestID: resp.RequestID},
			})
		},
	}
	uploadCmd.Flags().StringVar(&filePath, "file", "", "Cwd-relative path to local MP4/MOV video file")
	uploadCmd.Flags().StringVar(&videoURL, "by-url", "", "Public video URL (UPLOAD_BY_URL)")
	uploadCmd.Flags().StringVar(&filename, "filename", "", "Optional display filename in Ocean Engine material library")
	uploadCmd.Flags().BoolVar(&asyncMode, "async", false, "Use async upload task endpoint with --by-url")

	// material +push with 2D matrix tiling (<=50 x <=50, product <= 1000)
	var targetsCSV, videosCSV, imagesCSV string
	pushCmd := &cobra.Command{
		Use:   "+push",
		Short: "Push videos/images across advertiser accounts with automatic 2D matrix tiling (<=50x<=50, product<=1000)",
		RunE: func(cmd *cobra.Command, args []string) error {
			targets := splitCSV(targetsCSV)
			videos := splitCSV(videosCSV)
			images := splitCSV(imagesCSV)
			if len(targets) == 0 || (len(videos) == 0 && len(images) == 0) {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--targets and at least one of --video-ids or --image-ids are required"}, nil, output.ExitError)
			}
			matField := "video_ids"
			mats := videos
			if len(mats) == 0 {
				matField = "image_ids"
				mats = images
			}
			tiles := guardrails.Tile2D(targets, mats, 50, 50, 1000)
			rt, err := app.resolveRuntime(cmd.Context(), !app.DryRun)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "auth", Message: err.Error()}, nil, output.ExitError)
			}
			if rt.Profile.Guardrails.ReadOnly {
				return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{Type: "guardrail", Subtype: "read_only_mode", Message: "profile is read_only"}, nil, output.ExitError)
			}
			if app.DryRun {
				return app.succeed(rt.Profile.Name, rt.AdvID, output.SuccessEnvelope{
					DryRun: true,
					Data: map[string]any{
						"endpoint":        "/open_api/2/file/material/bind/",
						"material_field":  matField,
						"total_targets":   len(targets),
						"total_materials": len(mats),
						"tile_count":      len(tiles),
						"tiles":           tiles,
					},
				})
			}

			var succeeded []any
			var failed []any
			for i, tile := range tiles {
				tIDs := make([]any, len(tile.Targets))
				for j, t := range tile.Targets {
					tIDs[j] = parseIDValue(t)
				}
				body := map[string]any{
					"advertiser_id":         parseIDValue(rt.AdvID),
					"target_advertiser_ids": tIDs,
					matField:                tile.Materials,
				}
				resp, err := rt.Client.DoJSON(cmd.Context(), http.MethodPost, "/open_api/2/file/material/bind/", nil, body)
				if err != nil {
					failed = append(failed, map[string]any{"tile": i + 1, "error": err.Error()})
					continue
				}
				if resp.Code != 0 {
					failed = append(failed, map[string]any{"tile": i + 1, "code": resp.Code, "message": resp.Message, "request_id": resp.RequestID})
					continue
				}
				partial := client.ExtractPartialFailures(resp.Data)
				if partial.HasPartialErrors {
					failed = append(failed, partial.Failed...)
				}
				succeeded = append(succeeded, map[string]any{"tile": i + 1, "request_id": resp.RequestID, "data": resp.Data})
			}

			hasFail := len(failed) > 0
			_ = audit.Append(audit.Entry{
				Profile:        rt.Profile.Name,
				AdvertiserID:   rt.AdvID,
				Command:        "material +push",
				Method:         http.MethodPost,
				Path:           "/open_api/2/file/material/bind/",
				Risk:           guardrails.RiskWrite,
				OK:             !hasFail,
				ExitCode:       boolExit(hasFail),
				PayloadSummary: map[string]any{"tiles": len(tiles), "targets": len(targets), "materials": len(mats)},
			})
			if err := app.succeed(rt.Profile.Name, rt.AdvID, output.SuccessEnvelope{
				PartialSuccess: hasFail,
				Data: map[string]any{
					"tile_count": len(tiles),
					"succeeded":  succeeded,
					"failed":     failed,
				},
			}); err != nil {
				return err
			}
			if hasFail {
				return &ExitError{Code: output.ExitPartialFail}
			}
			return nil
		},
	}
	pushCmd.Flags().StringVar(&targetsCSV, "targets", "", "Comma-separated target advertiser_ids")
	pushCmd.Flags().StringVar(&videosCSV, "video-ids", "", "Comma-separated video_ids to push")
	pushCmd.Flags().StringVar(&imagesCSV, "image-ids", "", "Comma-separated image_ids to push")

	anchorsCmd := &cobra.Command{
		Use:   "+list-anchors",
		Short: "List available native anchors (/open_api/v3.0/native_anchor/get/)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "material +list-anchors",
				Method:      http.MethodGet,
				Path:        "/open_api/v3.0/native_anchor/get/",
				BaseRisk:    guardrails.RiskRead,
			})
		},
	}

	parent.AddCommand(uploadCmd, pushCmd, anchorsCmd)
}

// ============================================================================
// Domain 5: audience (+lookup-region, +list-dmp)
// ============================================================================
func addAudienceShortcuts(parent *cobra.Command, app *App) {
	var regionLevel string
	regionCmd := &cobra.Command{
		Use:   "+lookup-region",
		Short: "Look up Ocean Engine administrative region IDs",
		RunE: func(cmd *cobra.Command, args []string) error {
			q := map[string]any{}
			if regionLevel != "" {
				q["region_level"] = regionLevel
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName:   "audience +lookup-region",
				Method:        http.MethodGet,
				Path:          "/open_api/2/tools/region/get/",
				BaseRisk:      guardrails.RiskRead,
				Query:         q,
				SkipAdvInject: true,
			})
		},
	}
	regionCmd.Flags().StringVar(&regionLevel, "level", "REGION_LEVEL_PROVINCE", "REGION_LEVEL_PROVINCE, REGION_LEVEL_CITY, REGION_LEVEL_DISTRICT, REGION_LEVEL_BUSINESS_DISTRICT")

	dmpCmd := &cobra.Command{
		Use:   "+list-dmp",
		Short: "List DMP custom audiences for the advertiser",
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "audience +list-dmp",
				Method:      http.MethodGet,
				Path:        "/open_api/2/dmp/custom_audience/select/",
				BaseRisk:    guardrails.RiskRead,
			})
		},
	}
	parent.AddCommand(regionCmd, dmpCmd)
}

// ============================================================================
// Domain 6: project (+list, +batch-create, +set-budget, +set-roi, +pause, +enable, +delete)
// ============================================================================
func addProjectShortcuts(parent *cobra.Command, app *App) {
	var status string
	var pageSize int
	var pageAll bool
	listCmd := &cobra.Command{
		Use:   "+list",
		Short: "List v3.0 projects (/open_api/v3.0/project/list/)",
		RunE: func(cmd *cobra.Command, args []string) error {
			q := map[string]any{"page_size": pageSize}
			if status != "" {
				q["filtering"] = map[string]any{"status": status}
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "project +list",
				Method:      http.MethodGet,
				Path:        "/open_api/v3.0/project/list/",
				BaseRisk:    guardrails.RiskRead,
				Query:       q,
				PageAll:     pageAll,
			})
		},
	}
	listCmd.Flags().StringVar(&status, "status", "", "Optional status filter (e.g. PROJECT_STATUS_ENABLE)")
	listCmd.Flags().IntVar(&pageSize, "page-size", 20, "Page size (max 100)")
	listCmd.Flags().BoolVar(&pageAll, "page-all", false, "Fetch all pages")

	// project +batch-create
	var fileSpec string
	batchCreateCmd := &cobra.Command{
		Use:   "+batch-create",
		Short: "Batch-create v3.0 projects from a JSON array (defaults each to operation=DISABLE)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBatchCreate(cmd.Context(), app, "project +batch-create", "/open_api/v3.0/project/create/", fileSpec)
		},
	}
	batchCreateCmd.Flags().StringVar(&fileSpec, "file", "", "JSON array as @relative/file.json, inline JSON, or '-'")

	// project +set-budget
	var budgetIDsCSV string
	var budget float64
	var currentBudget float64
	setBudgetCmd := &cobra.Command{
		Use:   "+set-budget",
		Short: "Update budget for v3.0 projects (auto 10-item chunking, spend-write, requires --yes)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(budgetIDsCSV)
			if len(ids) == 0 || budget <= 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids and positive --budget are required"}, nil, output.ExitError)
			}
			return runChunkedBatch(cmd.Context(), app, chunkedBatchSpec{
				CommandName:      "project +set-budget",
				Path:             "/open_api/v3.0/project/budget/update/",
				BaseRisk:         guardrails.RiskSpendWrite,
				IDs:              ids,
				ChunkCap:         10,
				CurrentBudgetCNY: currentBudget,
				BuildBody: func(advID string, chunk []string) map[string]any {
					data := make([]any, len(chunk))
					for i, id := range chunk {
						data[i] = map[string]any{"project_id": parseIDValue(id), "budget": budget}
					}
					return map[string]any{"advertiser_id": parseIDValue(advID), "data": data}
				},
			})
		},
	}
	setBudgetCmd.Flags().StringVar(&budgetIDsCSV, "ids", "", "Comma-separated project_ids")
	setBudgetCmd.Flags().Float64Var(&budget, "budget", 0, "New budget in CNY")
	setBudgetCmd.Flags().Float64Var(&currentBudget, "current-budget", 0, "Optional current budget for max_budget_increase_pct guardrail")

	// project +set-roi
	var roiIDsCSV string
	var roiGoal float64
	setROICmd := &cobra.Command{
		Use:   "+set-roi",
		Short: "Update ROI goal for v3.0 projects (auto 10-item chunking, spend-write, requires --yes)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(roiIDsCSV)
			if len(ids) == 0 || roiGoal <= 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids and positive --roi are required"}, nil, output.ExitError)
			}
			return runChunkedBatch(cmd.Context(), app, chunkedBatchSpec{
				CommandName: "project +set-roi",
				Path:        "/open_api/v3.0/project/roi_goal/update/",
				BaseRisk:    guardrails.RiskSpendWrite,
				IDs:         ids,
				ChunkCap:    10,
				BuildBody: func(advID string, chunk []string) map[string]any {
					data := make([]any, len(chunk))
					for i, id := range chunk {
						data[i] = map[string]any{"project_id": parseIDValue(id), "roi_goal": roiGoal}
					}
					return map[string]any{"advertiser_id": parseIDValue(advID), "data": data}
				},
			})
		},
	}
	setROICmd.Flags().StringVar(&roiIDsCSV, "ids", "", "Comma-separated project_ids")
	setROICmd.Flags().Float64Var(&roiGoal, "roi", 0, "Target ROI goal (e.g. 0.35)")

	// project +pause / +enable
	var pauseIDsCSV, enableIDsCSV, delIDsCSV string
	pauseCmd := &cobra.Command{
		Use:   "+pause",
		Short: "Pause v3.0 projects safely (opt_status=DISABLE, auto 10-item chunking)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(pauseIDsCSV)
			if len(ids) == 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids is required"}, nil, output.ExitError)
			}
			return runChunkedBatch(cmd.Context(), app, chunkedBatchSpec{
				CommandName: "project +pause",
				Path:        "/open_api/v3.0/project/status/update/",
				BaseRisk:    guardrails.RiskWrite,
				IDs:         ids,
				ChunkCap:    10,
				BuildBody: func(advID string, chunk []string) map[string]any {
					data := make([]any, len(chunk))
					for i, id := range chunk {
						data[i] = map[string]any{"project_id": parseIDValue(id), "opt_status": "DISABLE"}
					}
					return map[string]any{"advertiser_id": parseIDValue(advID), "data": data}
				},
			})
		},
	}
	pauseCmd.Flags().StringVar(&pauseIDsCSV, "ids", "", "Comma-separated project_ids")

	enableCmd := &cobra.Command{
		Use:   "+enable",
		Short: "Enable v3.0 projects (opt_status=ENABLE, spend-write, requires --yes)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(enableIDsCSV)
			if len(ids) == 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids is required"}, nil, output.ExitError)
			}
			return runChunkedBatch(cmd.Context(), app, chunkedBatchSpec{
				CommandName: "project +enable",
				Path:        "/open_api/v3.0/project/status/update/",
				BaseRisk:    guardrails.RiskSpendWrite,
				IDs:         ids,
				ChunkCap:    10,
				BuildBody: func(advID string, chunk []string) map[string]any {
					data := make([]any, len(chunk))
					for i, id := range chunk {
						data[i] = map[string]any{"project_id": parseIDValue(id), "opt_status": "ENABLE"}
					}
					return map[string]any{"advertiser_id": parseIDValue(advID), "data": data}
				},
			})
		},
	}
	enableCmd.Flags().StringVar(&enableIDsCSV, "ids", "", "Comma-separated project_ids")

	deleteCmd := &cobra.Command{
		Use:   "+delete",
		Short: "Delete v3.0 projects permanently (destructive-write, requires --yes)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(delIDsCSV)
			if len(ids) == 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids is required"}, nil, output.ExitError)
			}
			return runChunkedBatch(cmd.Context(), app, chunkedBatchSpec{
				CommandName: "project +delete",
				Path:        "/open_api/v3.0/project/delete/",
				BaseRisk:    guardrails.RiskDestructiveWrite,
				IDs:         ids,
				ChunkCap:    10,
				BuildBody: func(advID string, chunk []string) map[string]any {
					pIDs := make([]any, len(chunk))
					for i, id := range chunk {
						pIDs[i] = parseIDValue(id)
					}
					return map[string]any{"advertiser_id": parseIDValue(advID), "project_ids": pIDs}
				},
			})
		},
	}
	deleteCmd.Flags().StringVar(&delIDsCSV, "ids", "", "Comma-separated project_ids")

	parent.AddCommand(listCmd, batchCreateCmd, setBudgetCmd, setROICmd, pauseCmd, enableCmd, deleteCmd)
}

// ============================================================================
// Domain 7: promotion (+list, +batch-create, +toggle, +update-materials, +reject-reasons, +delete)
// ============================================================================
func addPromotionShortcuts(parent *cobra.Command, app *App) {
	var projectID, status string
	var pageSize int
	var pageAll bool
	listCmd := &cobra.Command{
		Use:   "+list",
		Short: "List v3.0 promotions (/open_api/v3.0/promotion/list/)",
		RunE: func(cmd *cobra.Command, args []string) error {
			q := map[string]any{"page_size": pageSize}
			filt := map[string]any{}
			if projectID != "" {
				filt["project_id"] = parseIDValue(projectID)
			}
			if status != "" {
				filt["status"] = status
			}
			if len(filt) > 0 {
				q["filtering"] = filt
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "promotion +list",
				Method:      http.MethodGet,
				Path:        "/open_api/v3.0/promotion/list/",
				BaseRisk:    guardrails.RiskRead,
				Query:       q,
				PageAll:     pageAll,
			})
		},
	}
	listCmd.Flags().StringVar(&projectID, "project-id", "", "Filter by project_id")
	listCmd.Flags().StringVar(&status, "status", "", "Filter by status")
	listCmd.Flags().IntVar(&pageSize, "page-size", 20, "Page size")
	listCmd.Flags().BoolVar(&pageAll, "page-all", false, "Fetch all pages")

	var fileSpec string
	batchCreateCmd := &cobra.Command{
		Use:   "+batch-create",
		Short: "Batch-create v3.0 promotions from a JSON array (defaults each to operation=DISABLE)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBatchCreate(cmd.Context(), app, "promotion +batch-create", "/open_api/v3.0/promotion/create/", fileSpec)
		},
	}
	batchCreateCmd.Flags().StringVar(&fileSpec, "file", "", "JSON array as @relative/file.json, inline JSON, or '-'")

	var toggleIDsCSV, toggleStatus string
	toggleCmd := &cobra.Command{
		Use:   "+toggle",
		Short: "Enable or disable v3.0 promotions (auto 10-item chunking; ENABLE requires --yes)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(toggleIDsCSV)
			st := strings.ToUpper(strings.TrimSpace(toggleStatus))
			if len(ids) == 0 || (st != "ENABLE" && st != "DISABLE") {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids and --status ENABLE|DISABLE are required"}, nil, output.ExitError)
			}
			risk := guardrails.RiskWrite
			if st == "ENABLE" {
				risk = guardrails.RiskSpendWrite
			}
			return runChunkedBatch(cmd.Context(), app, chunkedBatchSpec{
				CommandName: "promotion +toggle",
				Path:        "/open_api/v3.0/promotion/status/update/",
				BaseRisk:    risk,
				IDs:         ids,
				ChunkCap:    10,
				BuildBody: func(advID string, chunk []string) map[string]any {
					data := make([]any, len(chunk))
					for i, id := range chunk {
						data[i] = map[string]any{"promotion_id": parseIDValue(id), "opt_status": st}
					}
					return map[string]any{"advertiser_id": parseIDValue(advID), "data": data}
				},
			})
		},
	}
	toggleCmd.Flags().StringVar(&toggleIDsCSV, "ids", "", "Comma-separated promotion_ids")
	toggleCmd.Flags().StringVar(&toggleStatus, "status", "DISABLE", "Target opt_status: ENABLE or DISABLE")

	// promotion +update-materials (safe read-modify-write!)
	var promoID, appendVideos, removeVideos, appendTitles, removeTitles string
	updateMatCmd := &cobra.Command{
		Use:   "+update-materials",
		Short: "Safe read-modify-write update of promotion videos/titles (avoids full-list overwrite trap)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if promoID == "" {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--promotion-id is required"}, nil, output.ExitError)
			}
			addV := splitCSV(appendVideos)
			rmV := splitCSV(removeVideos)
			addT := splitCSV(appendTitles)
			rmT := splitCSV(removeTitles)
			if len(addV)+len(rmV)+len(addT)+len(rmT) == 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "specify at least one of --append-videos, --remove-videos, --append-titles, --remove-titles"}, nil, output.ExitError)
			}

			// In dry-run without live token, show the RMW plan
			rt, err := app.resolveRuntime(cmd.Context(), !app.DryRun)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "auth", Message: err.Error()}, nil, output.ExitError)
			}
			if app.DryRun && rt.Client.AccessToken == "" {
				return app.succeed(rt.Profile.Name, rt.AdvID, output.SuccessEnvelope{
					DryRun: true,
					Data: map[string]any{
						"mode":          "read-modify-write",
						"promotion_id":  promoID,
						"append_videos": addV,
						"remove_videos": rmV,
						"append_titles": addT,
						"remove_titles": rmT,
						"steps":         []string{"GET /open_api/v3.0/promotion/list/ (snapshot existing)", "merge video/title lists", "POST /open_api/v3.0/promotion/update/"},
					},
				})
			}

			// 1. Read existing promotion
			getResp, err := rt.Client.DoJSON(cmd.Context(), http.MethodGet, "/open_api/v3.0/promotion/list/", map[string]any{
				"advertiser_id": rt.AdvID,
				"filtering":     map[string]any{"ids": []any{parseIDValue(promoID)}},
			}, nil)
			if err != nil || getResp.Code != 0 {
				msg := ""
				if err != nil {
					msg = err.Error()
				} else {
					msg = fmt.Sprintf("code=%d %s", getResp.Code, getResp.Message)
				}
				return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{Type: "api", Message: "snapshot promotion failed: " + msg}, nil, output.ExitError)
			}

			dm, _ := getResp.Data.(map[string]any)
			list, _ := dm["list"].([]any)
			if len(list) == 0 {
				return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{Type: "not_found", Message: fmt.Sprintf("promotion %s not found", promoID)}, nil, output.ExitError)
			}
			existing, _ := list[0].(map[string]any)
			pm, _ := existing["promotion_materials"].(map[string]any)
			if pm == nil {
				pm = map[string]any{}
			}
			mergedPM := map[string]any{}

			if len(addV) > 0 || len(rmV) > 0 {
				rmSet := toSet(rmV)
				var nextV []any
				if curV, ok := pm["video_material_list"].([]any); ok {
					for _, item := range curV {
						im, _ := item.(map[string]any)
						vid := fmt.Sprint(im["video_id"])
						if !rmSet[vid] {
							nextV = append(nextV, item)
						}
					}
				}
				for _, v := range addV {
					nextV = append(nextV, map[string]any{"video_id": v})
				}
				mergedPM["video_material_list"] = nextV
			}
			if len(addT) > 0 || len(rmT) > 0 {
				rmSet := toSet(rmT)
				var nextT []any
				if curT, ok := pm["title_material_list"].([]any); ok {
					for _, item := range curT {
						im, _ := item.(map[string]any)
						txt := fmt.Sprint(im["title"])
						if !rmSet[txt] {
							nextT = append(nextT, item)
						}
					}
				}
				for _, t := range addT {
					nextT = append(nextT, map[string]any{"title": t})
				}
				mergedPM["title_material_list"] = nextT
			}

			body := map[string]any{
				"advertiser_id":       parseIDValue(rt.AdvID),
				"promotion_id":        parseIDValue(promoID),
				"promotion_materials": mergedPM,
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "promotion +update-materials",
				Method:      http.MethodPost,
				Path:        "/open_api/v3.0/promotion/update/",
				BaseRisk:    guardrails.RiskWrite,
				Body:        body,
			})
		},
	}
	updateMatCmd.Flags().StringVar(&promoID, "promotion-id", "", "Target promotion_id")
	updateMatCmd.Flags().StringVar(&appendVideos, "append-videos", "", "Comma-separated video_ids to append")
	updateMatCmd.Flags().StringVar(&removeVideos, "remove-videos", "", "Comma-separated video_ids to remove")
	updateMatCmd.Flags().StringVar(&appendTitles, "append-titles", "", "Comma-separated titles to append")
	updateMatCmd.Flags().StringVar(&removeTitles, "remove-titles", "", "Comma-separated titles to remove")

	// promotion +reject-reasons
	var rejectIDsCSV string
	rejectCmd := &cobra.Command{
		Use:   "+reject-reasons",
		Short: "Fetch audit rejection reasons for promotions (auto 10-item chunking)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(rejectIDsCSV)
			if len(ids) == 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids is required"}, nil, output.ExitError)
			}
			chunks := guardrails.ChunkStrings(ids, 10)
			if len(chunks) == 1 {
				idVals := make([]any, len(chunks[0]))
				for i, id := range chunks[0] {
					idVals[i] = parseIDValue(id)
				}
				return app.executeEndpoint(cmd.Context(), execRequest{
					CommandName: "promotion +reject-reasons",
					Method:      http.MethodGet,
					Path:        "/open_api/v3.0/promotion/reject_reason/get/",
					BaseRisk:    guardrails.RiskRead,
					Query:       map[string]any{"promotion_ids": idVals},
				})
			}
			rt, err := app.resolveRuntime(cmd.Context(), !app.DryRun)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "auth", Message: err.Error()}, nil, output.ExitError)
			}
			var combined []any
			for _, ch := range chunks {
				idVals := make([]any, len(ch))
				for i, id := range ch {
					idVals[i] = parseIDValue(id)
				}
				resp, err := rt.Client.DoJSON(cmd.Context(), http.MethodGet, "/open_api/v3.0/promotion/reject_reason/get/", map[string]any{
					"advertiser_id": rt.AdvID,
					"promotion_ids": idVals,
				}, nil)
				if err != nil {
					return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{Type: "network", Message: err.Error()}, nil, output.ExitError)
				}
				if resp.Code != 0 {
					return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{Type: "api", Code: resp.Code, RequestID: resp.RequestID, Message: resp.Message}, nil, output.ExitError)
				}
				combined = append(combined, resp.Data)
			}
			return app.succeed(rt.Profile.Name, rt.AdvID, output.SuccessEnvelope{Data: map[string]any{"chunks": combined}})
		},
	}
	rejectCmd.Flags().StringVar(&rejectIDsCSV, "ids", "", "Comma-separated promotion_ids")

	var delIDsCSV string
	deleteCmd := &cobra.Command{
		Use:   "+delete",
		Short: "Delete v3.0 promotions permanently (destructive-write, requires --yes)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(delIDsCSV)
			if len(ids) == 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids is required"}, nil, output.ExitError)
			}
			return runChunkedBatch(cmd.Context(), app, chunkedBatchSpec{
				CommandName: "promotion +delete",
				Path:        "/open_api/v3.0/promotion/delete/",
				BaseRisk:    guardrails.RiskDestructiveWrite,
				IDs:         ids,
				ChunkCap:    10,
				BuildBody: func(advID string, chunk []string) map[string]any {
					pIDs := make([]any, len(chunk))
					for i, id := range chunk {
						pIDs[i] = parseIDValue(id)
					}
					return map[string]any{"advertiser_id": parseIDValue(advID), "promotion_ids": pIDs}
				},
			})
		},
	}
	deleteCmd.Flags().StringVar(&delIDsCSV, "ids", "", "Comma-separated promotion_ids")

	parent.AddCommand(listCmd, batchCreateCmd, toggleCmd, updateMatCmd, rejectCmd, deleteCmd)
}

// ============================================================================
// Domain 8: comment (+hide-negative)
// ============================================================================
func addCommentShortcuts(parent *cobra.Command, app *App) {
	var idsCSV string
	hideCmd := &cobra.Command{
		Use:   "+hide-negative",
		Short: "Hide negative ad comments by comment IDs (/open_api/v3.0/tools/comment/hide/)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := splitCSV(idsCSV)
			if len(ids) == 0 {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--ids is required (fetch IDs via 'ocean comment call tools.comment.get.v3.0')"}, nil, output.ExitError)
			}
			cIDs := make([]any, len(ids))
			for i, id := range ids {
				cIDs[i] = parseIDValue(id)
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "comment +hide-negative",
				Method:      http.MethodPost,
				Path:        "/open_api/v3.0/tools/comment/hide/",
				BaseRisk:    guardrails.RiskWrite,
				Body:        map[string]any{"comment_ids": cIDs},
			})
		},
	}
	hideCmd.Flags().StringVar(&idsCSV, "ids", "", "Comma-separated comment_ids to hide")
	parent.AddCommand(hideCmd)
}

// ============================================================================
// Domain 9: report (+daily, +materials)
// ============================================================================
func addReportShortcuts(parent *cobra.Command, app *App) {
	var startDate, endDate, level string
	var pageAll bool
	dailyCmd := &cobra.Command{
		Use:   "+daily",
		Short: "Pull daily performance metrics by project or promotion level",
		RunE: func(cmd *cobra.Command, args []string) error {
			if startDate == "" || endDate == "" {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--start and --end (YYYY-MM-DD) are required"}, nil, output.ExitError)
			}
			apiPath := "/open_api/v3.0/report/project/get/"
			if strings.EqualFold(level, "promotion") {
				apiPath = "/open_api/v3.0/report/promotion/get/"
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "report +daily",
				Method:      http.MethodGet,
				Path:        apiPath,
				BaseRisk:    guardrails.RiskRead,
				Query: map[string]any{
					"start_date": startDate,
					"end_date":   endDate,
				},
				PageAll: pageAll,
			})
		},
	}
	dailyCmd.Flags().StringVar(&startDate, "start", "", "Start date YYYY-MM-DD")
	dailyCmd.Flags().StringVar(&endDate, "end", "", "End date YYYY-MM-DD")
	dailyCmd.Flags().StringVar(&level, "level", "project", "Granularity: project or promotion")
	dailyCmd.Flags().BoolVar(&pageAll, "page-all", false, "Fetch all pages")

	var mStart, mEnd string
	var mPageAll bool
	matCmd := &cobra.Command{
		Use:   "+materials",
		Short: "Pull creative/material-level performance report (/open_api/v3.0/report/material/get/)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if mStart == "" || mEnd == "" {
				return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--start and --end (YYYY-MM-DD) are required"}, nil, output.ExitError)
			}
			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "report +materials",
				Method:      http.MethodGet,
				Path:        "/open_api/v3.0/report/material/get/",
				BaseRisk:    guardrails.RiskRead,
				Query: map[string]any{
					"start_date": mStart,
					"end_date":   mEnd,
				},
				PageAll: mPageAll,
			})
		},
	}
	matCmd.Flags().StringVar(&mStart, "start", "", "Start date YYYY-MM-DD")
	matCmd.Flags().StringVar(&mEnd, "end", "", "End date YYYY-MM-DD")
	matCmd.Flags().BoolVar(&mPageAll, "page-all", false, "Fetch all pages")

	parent.AddCommand(dailyCmd, matCmd)
}

// ============================================================================
// Shared Batch Helpers (10-item chunking + batch-create ledger)
// ============================================================================

type chunkedBatchSpec struct {
	CommandName      string
	Path             string
	BaseRisk         string
	IDs              []string
	ChunkCap         int
	CurrentBudgetCNY float64
	BuildBody        func(advID string, chunk []string) map[string]any
}

func runChunkedBatch(ctx context.Context, app *App, spec chunkedBatchSpec) error {
	rt, err := app.resolveRuntime(ctx, false)
	if err != nil {
		return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
	}
	// Check max_batch_size against total ID count across chunks
	if rt.Profile.Guardrails.MaxBatchSize > 0 && len(spec.IDs) > rt.Profile.Guardrails.MaxBatchSize {
		return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{
			Type:    "guardrail",
			Subtype: "batch_size_exceeded",
			Risk:    spec.BaseRisk,
			Action:  spec.CommandName,
			Message: fmt.Sprintf("batch affects %d objects, exceeding profile guardrail max_batch_size (%d)", len(spec.IDs), rt.Profile.Guardrails.MaxBatchSize),
			Hint:    "Split into smaller batches or adjust 'ocean config guardrails --max-batch-size <n>'",
		}, nil, output.ExitError)
	}

	chunks := guardrails.ChunkStrings(spec.IDs, spec.ChunkCap)
	if len(chunks) == 1 {
		return app.executeEndpoint(ctx, execRequest{
			CommandName:      spec.CommandName,
			Method:           http.MethodPost,
			Path:             spec.Path,
			BaseRisk:         spec.BaseRisk,
			Body:             spec.BuildBody(rt.AdvID, chunks[0]),
			CurrentBudgetCNY: spec.CurrentBudgetCNY,
		})
	}

	// Pre-validate every chunk through guardrails before executing any chunk
	var sampleImpact *guardrails.ImpactSummary
	var previews []map[string]any
	for _, ch := range chunks {
		body := spec.BuildBody(rt.AdvID, ch)
		imp, pErr := guardrails.CheckPolicy(rt.Profile.Guardrails, spec.BaseRisk, http.MethodPost, spec.Path, rt.AdvID, body, guardrails.CheckOptions{
			ConfirmBroadTargeting: app.ConfirmBroadTargeting,
			CurrentBudgetCNY:      spec.CurrentBudgetCNY,
			SkipBatchLimit:        true,
		})
		if pErr != nil {
			return app.fail(rt.Profile.Name, rt.AdvID, *pErr, imp, output.ExitError)
		}
		sampleImpact = imp
		previews = append(previews, body)
	}
	sampleImpact.AffectedCount = len(spec.IDs)

	if app.DryRun {
		return app.succeed(rt.Profile.Name, rt.AdvID, output.SuccessEnvelope{
			DryRun: true,
			Data: map[string]any{
				"endpoint":      spec.Path,
				"total_ids":     len(spec.IDs),
				"chunk_count":   len(chunks),
				"chunk_cap":     spec.ChunkCap,
				"chunk_payload": previews,
			},
			Impact: sampleImpact,
		})
	}

	if guardrails.RequiresConfirmation(sampleImpact.Risk) && !app.Yes {
		return app.fail(rt.Profile.Name, rt.AdvID, guardrails.ConfirmationError(
			sampleImpact.Risk,
			spec.CommandName,
			fmt.Sprintf("Affects %d objects across %d chunks. Preview with --dry-run, then re-run with --yes", len(spec.IDs), len(chunks)),
		), sampleImpact, output.ExitConfirmGate)
	}

	rtAuth, err := app.resolveRuntime(ctx, true)
	if err != nil {
		return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{Type: "auth", Message: err.Error()}, sampleImpact, output.ExitError)
	}

	var succeeded []any
	var failed []any
	for idx, body := range previews {
		resp, err := rtAuth.Client.DoJSON(ctx, http.MethodPost, spec.Path, nil, body)
		if err != nil {
			failed = append(failed, map[string]any{"chunk": idx + 1, "ids": chunks[idx], "error": err.Error()})
			continue
		}
		if resp.Code != 0 {
			failed = append(failed, map[string]any{"chunk": idx + 1, "ids": chunks[idx], "code": resp.Code, "message": resp.Message, "request_id": resp.RequestID})
			continue
		}
		partial := client.ExtractPartialFailures(resp.Data)
		if partial.HasPartialErrors {
			failed = append(failed, partial.Failed...)
			succeeded = append(succeeded, partial.Succeeded...)
		} else {
			succeeded = append(succeeded, map[string]any{"chunk": idx + 1, "request_id": resp.RequestID, "data": resp.Data})
		}
	}

	hasFail := len(failed) > 0
	_ = audit.Append(audit.Entry{
		Profile:        rtAuth.Profile.Name,
		AdvertiserID:   rtAuth.AdvID,
		Command:        spec.CommandName,
		Method:         http.MethodPost,
		Path:           spec.Path,
		Risk:           sampleImpact.Risk,
		OK:             !hasFail,
		ExitCode:       boolExit(hasFail),
		PayloadSummary: map[string]any{"total_ids": len(spec.IDs), "chunks": len(chunks)},
	})
	if err := app.succeed(rtAuth.Profile.Name, rtAuth.AdvID, output.SuccessEnvelope{
		PartialSuccess: hasFail,
		Data:           map[string]any{"chunk_count": len(chunks), "succeeded": succeeded, "failed": failed},
		Impact:         sampleImpact,
	}); err != nil {
		return err
	}
	if hasFail {
		return &ExitError{Code: output.ExitPartialFail}
	}
	return nil
}

func runBatchCreate(ctx context.Context, app *App, cmdName, apiPath, fileSpec string) error {
	if strings.TrimSpace(fileSpec) == "" {
		return app.fail("", "", output.ErrorDetail{Type: "validation", Message: "--file is required (JSON array or object via @relative/file.json, inline JSON, or '-')"}, nil, output.ExitError)
	}
	raw, err := loadJSONInput(fileSpec)
	if err != nil {
		return app.fail("", "", output.ErrorDetail{Type: "input", Message: err.Error()}, nil, output.ExitError)
	}
	var items []map[string]any
	switch t := raw.(type) {
	case []any:
		for i, el := range t {
			m, ok := el.(map[string]any)
			if !ok {
				return app.fail("", "", output.ErrorDetail{Type: "input", Message: fmt.Sprintf("item %d must be a JSON object", i)}, nil, output.ExitError)
			}
			items = append(items, m)
		}
	case map[string]any:
		items = []map[string]any{t}
	default:
		return app.fail("", "", output.ErrorDetail{Type: "input", Message: "expected JSON object or array of objects"}, nil, output.ExitError)
	}
	if len(items) == 1 {
		return app.executeEndpoint(ctx, execRequest{
			CommandName: cmdName,
			Method:      http.MethodPost,
			Path:        apiPath,
			Body:        items[0],
		})
	}

	rt, err := app.resolveRuntime(ctx, false)
	if err != nil {
		return app.fail("", "", output.ErrorDetail{Type: "config", Message: err.Error()}, nil, output.ExitError)
	}
	if rt.Profile.Guardrails.MaxBatchSize > 0 && len(items) > rt.Profile.Guardrails.MaxBatchSize {
		return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{
			Type:    "guardrail",
			Subtype: "batch_size_exceeded",
			Message: fmt.Sprintf("batch-create has %d items, exceeding max_batch_size (%d)", len(items), rt.Profile.Guardrails.MaxBatchSize),
		}, nil, output.ExitError)
	}

	highestRisk := guardrails.RiskWrite
	for i := range items {
		if rt.AdvID != "" {
			if _, ok := items[i]["advertiser_id"]; !ok {
				items[i]["advertiser_id"] = parseIDValue(rt.AdvID)
			}
		}
		guardrails.ApplyDefaultCreateStatus(rt.Profile.Guardrails, apiPath, items[i])
		imp, pErr := guardrails.CheckPolicy(rt.Profile.Guardrails, "", http.MethodPost, apiPath, rt.AdvID, items[i], guardrails.CheckOptions{
			ConfirmBroadTargeting: app.ConfirmBroadTargeting,
		})
		if pErr != nil {
			pErr.Message = fmt.Sprintf("item[%d]: %s", i, pErr.Message)
			return app.fail(rt.Profile.Name, rt.AdvID, *pErr, imp, output.ExitError)
		}
		if imp.Risk == guardrails.RiskSpendWrite || imp.Risk == guardrails.RiskDestructiveWrite {
			highestRisk = imp.Risk
		}
	}

	if app.DryRun {
		return app.succeed(rt.Profile.Name, rt.AdvID, output.SuccessEnvelope{
			DryRun: true,
			Data:   map[string]any{"endpoint": apiPath, "count": len(items), "items": items, "risk": highestRisk},
		})
	}
	if guardrails.RequiresConfirmation(highestRisk) && !app.Yes {
		return app.fail(rt.Profile.Name, rt.AdvID, guardrails.ConfirmationError(
			highestRisk,
			cmdName,
			"One or more items have ENABLE or INFINITE budget. Preview with --dry-run, then re-run with --yes",
		), nil, output.ExitConfirmGate)
	}

	rtAuth, err := app.resolveRuntime(ctx, true)
	if err != nil {
		return app.fail(rt.Profile.Name, rt.AdvID, output.ErrorDetail{Type: "auth", Message: err.Error()}, nil, output.ExitError)
	}
	var succeeded []any
	var failed []any
	for i, item := range items {
		resp, err := rtAuth.Client.DoJSON(ctx, http.MethodPost, apiPath, nil, item)
		if err != nil {
			failed = append(failed, map[string]any{"index": i, "error": err.Error()})
			continue
		}
		if resp.Code != 0 {
			failed = append(failed, map[string]any{"index": i, "code": resp.Code, "message": resp.Message, "request_id": resp.RequestID})
			continue
		}
		succeeded = append(succeeded, map[string]any{"index": i, "request_id": resp.RequestID, "data": resp.Data})
	}
	hasFail := len(failed) > 0
	if err := app.succeed(rtAuth.Profile.Name, rtAuth.AdvID, output.SuccessEnvelope{
		PartialSuccess: hasFail,
		Data:           map[string]any{"count": len(items), "succeeded": succeeded, "failed": failed},
	}); err != nil {
		return err
	}
	if hasFail {
		return &ExitError{Code: output.ExitPartialFail}
	}
	return nil
}

func boolExit(hasFail bool) int {
	if hasFail {
		return output.ExitPartialFail
	}
	return output.ExitOK
}

func toSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

// unused helper check guard
var _ = strconv.Itoa
