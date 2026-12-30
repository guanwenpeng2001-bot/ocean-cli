package cli

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/output"
	"github.com/guanwenpeng2001-bot/ocean-cli/internal/skills"
)

func newSkillsCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skills",
		Short: "Browse and read embedded Agent Skills (operating protocols & workflows)",
	}

	listCmd := &cobra.Command{
		Use:   "list [filter]",
		Short: "List embedded skills",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filter := ""
			if len(args) == 1 {
				filter = args[0]
			}
			list, err := skills.List(filter)
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "skills", Message: err.Error()}, nil, output.ExitError)
			}
			cnt := len(list)
			return app.succeed("", "", output.SuccessEnvelope{
				Data: map[string]any{"skills": list},
				Meta: &output.Meta{Count: &cnt},
			})
		},
	}

	var asJSON bool
	readCmd := &cobra.Command{
		Use:   "read <skill-name-or-path>",
		Short: "Read an embedded skill's Markdown guide (e.g. 'ocean skills read ocean-shared')",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resolved, content, err := skills.Read(args[0])
			if err != nil {
				return app.fail("", "", output.ErrorDetail{Type: "not_found", Message: err.Error()}, nil, output.ExitError)
			}
			if asJSON || cmd.InheritedFlags().Changed("format") || app.JQ != "" {
				return app.succeed("", "", output.SuccessEnvelope{
					Data: map[string]any{"path": resolved, "content": content},
				})
			}
			_, _ = fmt.Fprint(app.Stdout, content)
			return nil
		},
	}
	readCmd.Flags().BoolVar(&asJSON, "json", false, "Wrap markdown content inside standard JSON envelope")

	cmd.AddCommand(listCmd, readCmd)
	return cmd
}
