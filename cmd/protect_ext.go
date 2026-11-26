package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(armProfileCmd)
	rootCmd.AddCommand(speakerCmd)
	rootCmd.AddCommand(subscribeCmd)
	armProfileCmd.AddCommand(armProfileListCmd, armProfileGetCmd, armProfileArmCmd, armProfileDisarmCmd)
	speakerCmd.AddCommand(speakerStopSirenCmd)
	subscribeCmd.AddCommand(subscribeUpdatesCmd)
	subscribeUpdatesCmd.Flags().Bool("reconnect", false, "Reconnect with backoff when the stream drops")
}

// --- Arm profiles ---

var armProfileCmd = &cobra.Command{
	Use:   "arm-profile",
	Short: "Manage Protect arm profiles (alarm arm/disarm)",
}

var armProfileListCmd = &cobra.Command{
	Use: "list", Short: "List arm profiles", Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := newProtectClient()
		if err != nil {
			return err
		}
		var result any
		if err := client.GetJSON("/v1/external/arm-profiles", &result); err != nil {
			return err
		}
		return printAPIResult(result)
	},
}

var armProfileGetCmd = &cobra.Command{
	Use: "get <profile-id>", Short: "Get arm profile details", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := newProtectClient()
		if err != nil {
			return err
		}
		var result any
		if err := client.GetJSON(fmt.Sprintf("/v1/external/arm-profiles/%s", args[0]), &result); err != nil {
			return err
		}
		return printAPIResult(result)
	},
}

func armAction(action, verb string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		path := fmt.Sprintf("/v1/external/arm-profiles/%s/actions/%s", args[0], action)
		if flagDryRun {
			printer.Status(fmt.Sprintf("[dry-run] Would %s arm profile %s (POST %s)", verb, args[0], path))
			return nil
		}
		client, err := newProtectClient()
		if err != nil {
			return err
		}
		if _, err := client.Post(path, nil); err != nil {
			return err
		}
		printer.Success(fmt.Sprintf("Sent %s for arm profile %s", verb, args[0]))
		return nil
	}
}

var armProfileArmCmd = &cobra.Command{
	Use: "arm <profile-id>", Short: "Arm using a profile", Args: cobra.ExactArgs(1),
	RunE: armAction("arm", "arm"),
}

var armProfileDisarmCmd = &cobra.Command{
	Use: "disarm <profile-id>", Short: "Disarm using a profile", Args: cobra.ExactArgs(1),
	RunE: armAction("disarm", "disarm"),
}

// --- Speakers ---

var speakerCmd = &cobra.Command{
	Use:   "speaker",
	Short: "Control Protect speakers",
}

var speakerStopSirenCmd = &cobra.Command{
	Use: "stop-siren <speaker-id>", Short: "Stop a sounding siren on a speaker", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := fmt.Sprintf("/v1/speakers/%s/stop-siren", args[0])
		if flagDryRun {
			printer.Status(fmt.Sprintf("[dry-run] Would stop siren on speaker %s (POST %s)", args[0], path))
			return nil
		}
		client, err := newProtectClient()
		if err != nil {
			return err
		}
		if _, err := client.Post(path, nil); err != nil {
			return err
		}
		printer.Success(fmt.Sprintf("Stopped siren on speaker %s", args[0]))
		return nil
	},
}

// --- Subscribe ---

var subscribeCmd = &cobra.Command{
	Use:   "subscribe",
	Short: "Stream Protect updates as NDJSON",
}

var subscribeUpdatesCmd = &cobra.Command{
	Use:   "updates",
	Short: "Stream /v1/subscribe/updates, one JSON object per line on stdout",
	Long: `Opens the Protect update stream and writes each message as a single line of
JSON (NDJSON) to stdout, suitable for piping to jq, Loki/Vector or a monitor.
Status/reconnect notices go to stderr. Ctrl-C exits cleanly.

Examples:
  uictl subscribe updates
  uictl subscribe updates --reconnect | jq -c 'select(.item.modelKey=="camera")'`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := newProtectClient()
		if err != nil {
			return err
		}
		reconnect, _ := cmd.Flags().GetBool("reconnect")
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		enc := json.NewEncoder(os.Stdout)
		emit := func(m json.RawMessage) error { return enc.Encode(m) }
		if reconnect {
			return client.StreamWithReconnect(ctx, "/v1/subscribe/updates", emit, func(e error) {
				fmt.Fprintf(os.Stderr, "stream dropped (%v); reconnecting\n", e)
			})
		}
		if err := client.Stream(ctx, "/v1/subscribe/updates", emit); err != nil && ctx.Err() == nil {
			return err
		}
		return nil
	},
}
