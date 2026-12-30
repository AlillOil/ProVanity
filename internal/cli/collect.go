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
		Short: "按后缀类别收集 Tron 靓号钱包（run6+、ABABABAB、AAAABBBB）",
		RunE: func(cmd *cobra.Command, args []string) error {
			deviceIDs, _, err := local.ParseDeviceIDs(devices)
			if err != nil {
				return err
			}
			runCtx, stopSignals := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stopSignals()

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "正在收集 Tron 靓号后缀：run6（上限 %s），aaaa4bbbb4/abab8/run7/run8（每类上限 %s）\n",
				capLabel(maxRun6, 20), capLabel(maxPerClass, 5))
			fmt.Fprintf(out, "结果追加写入 %s（每行：地址、私钥、类别）；按 Ctrl+C 停止\n", output)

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
					fmt.Fprintf(out, "第 %d 段已开始（%s）计数 %s\n", event.Segment, event.Message, formatCollectCounts(event.Counts))
				case "progress":
					if time.Since(lastProgress) < 5*time.Second {
						return
					}
					lastProgress = time.Now()
					fmt.Fprintf(out, "第 %d 段：%s，已尝试 %d 次，计数 %s\n",
						event.Segment, human.FormatHashrate(event.Hashrate), event.Attempts, formatCollectCounts(event.Counts))
				case "recorded":
					fmt.Fprintf(out, "已记录 %s %s 计数 %s\n", event.Class, event.Address, formatCollectCounts(event.Counts))
				case "overflow":
					fmt.Fprintf(out, "警告：%s\n", event.Message)
				case "done":
					fmt.Fprintf(out, "所有类别均已达到上限，计数 %s\n", formatCollectCounts(event.Counts))
				}
			})
			if err != nil {
				return err
			}
			if runCtx.Err() != nil {
				fmt.Fprintln(out, "已停止；已记录的结果已保存")
			}
			printVerifyWarning(out)
			return nil
		},
	}

	cmd.Flags().StringVar(&output, "output", "", "追加写入已记录的地址/私钥/类别行的文件（必填）")
	cmd.Flags().StringVar(&devices, "devices", "all", "CUDA 设备编号（仅支持单 GPU；all = 第一块设备）")
	cmd.Flags().IntVar(&maxPerClass, "max-per-class", 0, "aaaa4bbbb4/abab8/run7/run8 每类的上限（默认 5，-1 = 不限）")
	cmd.Flags().IntVar(&maxRun6, "max-run6", 0, "run6 命中的上限（默认 20，-1 = 不限）")
	cmd.Flags().IntVar(&maxTotal, "max-total", 0, "记录命中总数达到此数后停止（0 = 不限总数）")
	_ = cmd.MarkFlagRequired("output")
	return cmd
}

func capLabel(value, fallback int) string {
	if value < 0 {
		return "不限"
	}
	if value > 0 {
		return fmt.Sprintf("%d 个", value)
	}
	return fmt.Sprintf("%d 个", fallback)
}

func formatCollectCounts(counts map[string]int) string {
	parts := make([]string, 0, len(local.CollectClasses))
	for _, class := range local.CollectClasses {
		parts = append(parts, fmt.Sprintf("%s=%d", class.Name, counts[class.Name]))
	}
	return strings.Join(parts, " ")
}

