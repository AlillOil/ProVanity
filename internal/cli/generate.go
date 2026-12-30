package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/woomai/provanity/internal/cliexit"
	"github.com/woomai/provanity/internal/human"
	"github.com/woomai/provanity/internal/local"
	"github.com/woomai/provanity/internal/tui"
	"github.com/woomai/provanity/internal/vanity"
	"golang.org/x/term"
)

func newGenerateCommand() *cobra.Command {
	var pattern string
	var devices string
	var selectGPU bool

	cmd := &cobra.Command{
		Use:   "generate",
		Short: "交互式本地生成 EVM 靓号钱包",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGenerate(cmd, pattern, devices, selectGPU, local.WalletEVM, vanity.ParsePattern)
		},
	}

	cmd.Flags().StringVar(&pattern, "pattern", "", "靓号模式；例如 pattern:dead 或 leading:0:4")
	cmd.Flags().StringVar(&devices, "devices", "all", "逗号分隔的 CUDA 设备编号，或 all")
	cmd.Flags().BoolVar(&selectGPU, "select-gpu", false, "开始前检测并选择 GPU 设备")
	return cmd
}

func newGenerateTronCommand() *cobra.Command {
	var pattern string
	var devices string
	var selectGPU bool

	cmd := &cobra.Command{
		Use:   "generate-tron",
		Short: "交互式本地生成 Tron 靓号钱包",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGenerate(cmd, pattern, devices, selectGPU, local.WalletTron, vanity.ParseTronPattern)
		},
	}

	cmd.Flags().StringVar(&pattern, "pattern", "", "Tron Base58 目标：prefix:ABC（地址以 TABC… 开头）或 suffix:xyz（地址以 …xyz 结尾）")
	cmd.Flags().StringVar(&devices, "devices", "all", "逗号分隔的 CUDA 设备编号，或 all")
	cmd.Flags().BoolVar(&selectGPU, "select-gpu", false, "开始前检测并选择 GPU 设备")
	return cmd
}

func runGenerate(cmd *cobra.Command, pattern, devices string, selectGPU bool, wallet local.WalletKind, parsePattern func(string) (vanity.Pattern, error)) error {
	if !isTerminal() {
		return cliexit.Printed(cmd, 1, "此命令需要交互式终端；无界面运行 EVM 请使用 provanity-worker 程序")
	}

	parsedPattern, err := parsePattern(pattern)
	if err != nil {
		return err
	}
	deviceIDs, requestedSelection, err := local.ParseDeviceIDs(devices)
	if err != nil {
		return err
	}
	if selectGPU {
		requestedSelection = true
	}
	runCtx, stopSignals := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stopSignals()

	deviceLabel := devices
	if requestedSelection {
		probeCtx, cancel := context.WithTimeout(runCtx, 20*time.Second)
		reportedDevices, err := local.ProbeDevices(probeCtx)
		cancel()
		if err != nil {
			return err
		}
		if len(reportedDevices) <= 1 {
			deviceIDs = nil
			deviceLabel = "all"
		} else {
			deviceIDs, err = tui.RunGPUSelect(reportedDevices)
			if err != nil {
				return err
			}
			deviceLabel = formatDeviceIDs(deviceIDs)
		}
	}

	opts := local.Options{
		Wallet:             wallet,
		Pattern:            parsedPattern,
		DeviceIDs:          deviceIDs,
		ProgressIntervalMS: 1000,
	}

	result, err := tui.RunDashboard(runCtx, tui.DashboardOptions{
		Pattern:     parsedPattern.String(),
		Devices:     deviceLabel,
		TargetScore: parsedPattern.TargetScore(),
		ScoreBase:   patternScoreBase(wallet),
	}, func(ctx context.Context, emit local.EmitFunc) (local.Result, error) {
		return local.Run(ctx, opts, emit)
	})
	if err != nil {
		if errors.Is(err, context.Canceled) && result.Address == "" {
			fmt.Fprintln(cmd.OutOrStdout(), "在找到任何候选地址之前已取消生成")
			return nil
		}
		if result.Address == "" {
			return err
		}
	}

	printFinalResult(cmd.OutOrStdout(), result)
	return nil
}

func printFinalResult(out io.Writer, result local.Result) {
	fmt.Fprintln(out, "")
	if result.Partial {
		fmt.Fprintln(out, "目前的最佳候选（搜索在达到目标前已停止）")
	}
	fmt.Fprintf(out, "地址：%s\n", result.Address)
	fmt.Fprintf(out, "私钥：%s\n", result.PrivateKey)
	fmt.Fprintf(out, "偏移量：%s\n", result.Offset)
	if result.Score > 0 {
		fmt.Fprintf(out, "得分：%s\n", formatScore(result.Score, result.TargetScore))
	}
	fmt.Fprintf(out, "耗时：%s\n", formatSeconds(result.Stats.ElapsedSec))
	fmt.Fprintf(out, "尝试次数：%d\n", result.Stats.Attempts)
	if result.Stats.Hashrate > 0 {
		fmt.Fprintf(out, "算力：%s%s\n", human.FormatHashrate(result.Stats.Hashrate), hashrateUncertainMarker(result.Stats.HashrateUncertain))
	}
	if result.OutputPath != "" {
		fmt.Fprintf(out, "明文结果文件：%s\n", result.OutputPath)
	}
	printVerifyWarning(out)
}

func printVerifyWarning(out io.Writer) {
	subhead := tui.YellowStyle.Render("存入真实资金前，请确认结果正确无误。")
	stepNum := func(n int) string {
		return tui.PinkStyle.Render(fmt.Sprintf("%d.", n))
	}
	body := strings.Join([]string{
		subhead,
		"",
		stepNum(1) + " 将私钥导入另一个钱包，核对",
		"   它推导出的地址与上面显示的一致。",
		stepNum(2) + " 先发送一笔小额测试交易，再转入",
		"   任何大额资金。",
	}, "\n")
	panel := tui.Panel("⚠  使用前请核对", body, 0, tui.RedColor())
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, panel)
}

func hashrateUncertainMarker(uncertain bool) string {
	if uncertain {
		return "*"
	}
	return ""
}

func formatScore(score, target int) string {
	if target > 0 {
		return fmt.Sprintf("%d/%d", score, target)
	}
	return fmt.Sprint(score)
}

func isTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// patternScoreBase is the address alphabet size for the wallet kind: Tron
// addresses are Base58, EVM addresses are hex. It feeds the dashboard's
// target-chance estimate.
func patternScoreBase(wallet local.WalletKind) int {
	if wallet == local.WalletTron {
		return 58
	}
	return 16
}

func formatDeviceIDs(ids []int) string {
	if len(ids) == 0 {
		return "all"
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, fmt.Sprint(id))
	}
	return strings.Join(parts, ",")
}

func formatSeconds(sec uint64) string {
	duration := time.Duration(sec) * time.Second
	h := int(duration.Hours())
	m := int(duration.Minutes()) % 60
	s := int(duration.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
