package cli

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"github.com/woomai/provanity/internal/config"
)

var version = "0.1.0-dev"

func NewRootCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "provanity",
		Short:         "使用 CUDA 生成 EVM 和 Tron 靓号钱包",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInteractiveWizard(cmd)
		},
	}
	cmd.SetVersionTemplate(versionInfo() + "\n")

	cmd.AddCommand(
		newBenchCommand(),
		newGenerateCommand(),
		newGenerateTronCommand(),
		newCollectTronCommand(),
	)

	return cmd
}

func versionInfo() string {
	var b strings.Builder
	fmt.Fprintf(&b, "provanity %s\n", version)
	fmt.Fprintf(&b, "操作系统/架构：%s/%s", runtime.GOOS, runtime.GOARCH)
	if paths, err := config.ResolvePaths(); err == nil {
		fmt.Fprintf(&b, "\n配置目录：%s", paths.ConfigDir)
		fmt.Fprintf(&b, "\n缓存目录：%s", paths.CacheDir)
	}
	return b.String()
}
