package cli

import (
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/output"
)

func newAPICmd(app *App) *cobra.Command {
	var paramsRaw, dataRaw string
	var pageAll bool
	var pageLimit int
	var pageDelay time.Duration

	cmd := &cobra.Command{
		Use:   "api <GET|POST> <path>",
		Short: "Tier 3 raw Ocean Engine Open API call (with local guardrails, auto-auth & audit)",
		Long: `Invoke any Ocean Engine Open API endpoint directly while retaining financial guardrails,
trap protection, OAuth token refresh, built-in --jq filtering, and audit logging.

Examples:
  ocean api GET /open_api/v3.0/project/list/ --params '{"advertiser_id": 123456, "page_size": 10}'
  ocean api POST /open_api/v3.0/project/create/ --data @project.json --dry-run`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			method := strings.ToUpper(strings.TrimSpace(args[0]))
			if method != http.MethodGet && method != http.MethodPost {
				return app.fail("", "", output.ErrorDetail{
					Type:    "validation",
					Message: "HTTP method must be GET or POST",
				}, nil, output.ExitError)
			}
			apiPath := args[1]

			query, err := loadJSONMap(paramsRaw)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "input", Message: "--params: " + err.Error()}, nil, output.ExitError)
			}
			body, err := loadJSONMap(dataRaw)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "input", Message: "--data: " + err.Error()}, nil, output.ExitError)
			}

			return app.executeEndpoint(cmd.Context(), execRequest{
				CommandName: "api " + method + " " + apiPath,
				Method:      method,
				Path:        apiPath,
				Query:       query,
				Body:        body,
				PageAll:     pageAll,
				PageLimit:   pageLimit,
				PageDelay:   pageDelay,
			})
		},
	}

	cmd.Flags().StringVar(&paramsRaw, "params", "", "Query parameters as JSON, @relative/file.json, or '-' (stdin)")
	cmd.Flags().StringVar(&dataRaw, "data", "", "JSON request body as JSON, @relative/file.json, or '-' (stdin)")
	cmd.Flags().BoolVar(&pageAll, "page-all", false, "Automatically paginate GET list responses")
	cmd.Flags().IntVar(&pageLimit, "page-limit", 50, "Max pages to fetch when --page-all is set")
	cmd.Flags().DurationVar(&pageDelay, "page-delay", 150*time.Millisecond, "Delay between pages when --page-all is set")
	return cmd
}
