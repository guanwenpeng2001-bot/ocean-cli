package cli

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/output"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/schema"
)

func newSchemaCmd(app *App) *cobra.Command {
	var domain, search string
	var depth int
	cmd := &cobra.Command{
		Use:   "schema [endpoint-id-or-path]",
		Short: "Inspect embedded Ocean Engine Open API schemas offline (386 AD endpoints)",
		Long: `Offline Open API schema catalog auto-generated from official ad_open_sdk_go.

Examples:
  ocean schema                              # List all domains and endpoint counts
  ocean schema --domain project             # List all endpoints in 'project' domain
  ocean schema --search roi --format table  # Full-text search across 386 endpoints
  ocean schema project.create.v3.0          # Expand full params, enums & nested body models`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cat, err := schema.Load()
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "schema", Message: err.Error()}, nil, output.ExitError)
			}

			// Specific endpoint inspection
			if len(args) == 1 {
				ep, candidates := cat.Find(args[0])
				if ep == nil {
					var cIDs []string
					for _, c := range candidates {
						cIDs = append(cIDs, c.ID)
					}
					hint := "Run 'ocean schema --search <keyword>' to find matching endpoint IDs"
					if len(cIDs) > 0 {
						hint = fmt.Sprintf("Did you mean one of: %v", cIDs)
					}
					return app.fail("", "", output.ErrorDetail{
						Type:    "not_found",
						Message: fmt.Sprintf("endpoint %q not found in embedded catalog", args[0]),
						Hint:    hint,
					}, nil, output.ExitError)
				}
				expanded := cat.ExpandEndpoint(ep, depth)
				return app.succeed("", "", output.SuccessEnvelope{Data: expanded})
			}

			// Filtered list
			if domain != "" || search != "" {
				eps := cat.Filter(domain, search)
				rows := make([]map[string]any, 0, len(eps))
				for _, e := range eps {
					rows = append(rows, map[string]any{
						"id":          e.ID,
						"domain":      e.Domain,
						"method":      e.Method,
						"path":        e.Path,
						"risk":        e.Risk,
						"batch_cap":   e.BatchCap,
						"description": e.Description,
					})
				}
				cnt := len(rows)
				return app.succeed("", "", output.SuccessEnvelope{
					Data: map[string]any{"endpoints": rows},
					Meta: &output.Meta{Count: &cnt},
				})
			}

			// Domain overview
			counts := cat.DomainCounts()
			var domNames []string
			for d := range counts {
				domNames = append(domNames, d)
			}
			sort.Strings(domNames)
			summary := make([]map[string]any, 0, len(domNames))
			for _, d := range domNames {
				summary = append(summary, map[string]any{"domain": d, "endpoints": counts[d]})
			}
			return app.succeed("", "", output.SuccessEnvelope{
				Data: map[string]any{
					"source_sdk":     cat.SourceSDK,
					"endpoint_count": cat.EndpointCount,
					"model_count":    cat.ModelCount,
					"domains":        summary,
					"hint":           "Use 'ocean schema --domain <name>' or 'ocean schema <endpoint-id>'",
				},
			})
		},
	}
	cmd.Flags().StringVar(&domain, "domain", "", "Filter endpoints by domain (project, promotion, material, asset, account, fund, audience, comment, report, tools, oauth)")
	cmd.Flags().StringVar(&search, "search", "", "Substring search across endpoint ID, path, and description")
	cmd.Flags().IntVar(&depth, "depth", 4, "Max nested model expansion depth when inspecting a single endpoint")
	return cmd
}
