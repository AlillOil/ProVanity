package cli

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/woomai/provanity/internal/human"
	"github.com/woomai/provanity/internal/local"
)

// newCollectTronCommand collects Tron vanity addresses across several
// suffix classes at once (any 6+ identical trailing characters, ABABABAB,
// AAAABBBB). Each recorded hit comes from a fresh keypair/seed segment, so
// recorded private keys are mutually unrelated. Results are appended to a
// local file; private keys are never printed to the console.
func newCollectTronCommand() *cobra.Command {
	var output string
	var devices string
	var maxTotal int
	var maxPerClass int
	var maxRun6 int

	cmd := &cobra.Command{
		Use:   "collect-tron",
		Short: "Collect Tron vanity wallets across suffix classes (run6+, ABABABAB, AAAABBBB)",
		RunE: func(cmd *cobra.Command, args []string) error {
			deviceIDs, _, err := local.ParseDeviceIDs(devices)
			if err != nil {
				return err
			}
			runCtx, stopSignals := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stopSignals()

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "collecting Tron vanity suffixes: run6 (cap %d), aaaa4bbbb4/abab8/run7/run8 (cap %d each)\n",
				capOrDefault(maxRun6, 20), capOrDefault(maxPerClass, 5))
			fmt.Fprintf(out, "results append to %s (address, private key, class per line); press Ctrl+C to stop\n", output)

			var lastProgress time.Time
			err = local.CollectTron(runCtx, local.CollectOptions{
				OutputPath:  output,
				DeviceIDs:   deviceIDs,
				MaxRun6:     maxRun6,
				MaxPerClass: maxPerClass,
				MaxTotal:    maxTotal,
			}, func(event local.CollectEvent) {
				switch event.Kind {
				case "segment":
					fmt.Fprintf(out, "segment %d started (%s) counts %s\n", event.Segment, event.Message, formatCollectCounts(event.Counts))
				case "progress":
					if time.Since(lastProgress) < 5*time.Second {
						return
					}
					lastProgress = time.Now()
					fmt.Fprintf(out, "segment %d: %s, %d attempts, counts %s\n",
						event.Segment, human.FormatHashrate(event.Hashrate), event.Attempts, formatCollectCounts(event.Counts))
				case "recorded":
					fmt.Fprintf(out, "recorded %s %s counts %s\n", event.Class, event.Address, formatCollectCounts(event.Counts))
				case "overflow":
					fmt.Fprintf(out, "warning: %s\n", event.Message)
				case "done":
					fmt.Fprintf(out, "all class caps reached, counts %s\n", formatCollectCounts(event.Counts))
				}
			})
			if err != nil {
				return err
			}
			if runCtx.Err() != nil {
				fmt.Fprintln(out, "stopped; recorded results are already saved")
			}
			printVerifyWarning(out)
			return nil
		},
	}

	cmd.Flags().StringVar(&output, "output", "", "file to append recorded address/private-key/class lines to (required)")
	cmd.Flags().StringVar(&devices, "devices", "all", "CUDA device id (single GPU only; all = first device)")
	cmd.Flags().IntVar(&maxPerClass, "max-per-class", 0, "cap per class for aaaa4bbbb4/abab8/run7/run8 (default 5)")
	cmd.Flags().IntVar(&maxRun6, "max-run6", 0, "cap for run6 hits (default 20)")
	cmd.Flags().IntVar(&maxTotal, "max-total", 0, "stop after this many recorded hits in total (0 = no total limit)")
	_ = cmd.MarkFlagRequired("output")
	return cmd
}

func capOrDefault(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

func formatCollectCounts(counts map[string]int) string {
	parts := make([]string, 0, len(local.CollectClasses))
	for _, class := range local.CollectClasses {
		parts = append(parts, fmt.Sprintf("%s=%d", class.Name, counts[class.Name]))
	}
	return strings.Join(parts, " ")
}

