package local

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	provanitycrypto "github.com/woomai/provanity/internal/crypto"
	"github.com/woomai/provanity/internal/cuda"
	"github.com/woomai/provanity/internal/gpu"
)

// CollectClasses lists the Tron multi-target vanity classes in code order
// (higher code = rarer). Names are written to the output file and shown in
// progress output.
var CollectClasses = []struct {
	Code int
	Name string
}{
	{cuda.TronMultiClassRun6, "run6"},
	{cuda.TronMultiClassAAAA4BBBB4, "aaaa4bbbb4"},
	{cuda.TronMultiClassABAB8, "abab8"},
	{cuda.TronMultiClassRun7, "run7"},
	{cuda.TronMultiClassRun8, "run8"},
}

func collectClassName(code int) string {
	for _, class := range CollectClasses {
		if class.Code == code {
			return class.Name
		}
	}
	return fmt.Sprintf("class%d", code)
}

type CollectOptions struct {
	// OutputPath receives one appended line per recorded hit:
	// "<tron address> <private key hex, no 0x> <class>". Created with
	// owner-only permissions where the platform supports them.
	OutputPath string
	DeviceIDs  []int
	// MaxRun6 caps recorded run6 hits (default 20 when <= 0). MaxPerClass
	// caps every other class (default 5 when <= 0).
	MaxRun6     int
	MaxPerClass int
	// MaxTotal stops collection after this many recorded hits in total
	// (<= 0 means no total limit; per-class caps still apply).
	MaxTotal int
	// ProgressIntervalMS is forwarded to the CUDA backend (default 1000).
	ProgressIntervalMS int
}

// capFor returns the recording cap for a class: a positive option value is
// the cap, a negative value means unlimited, and zero selects the default
// (20 for run6, 5 for every other class).
func (opts CollectOptions) capFor(code int) int {
	value, fallback := opts.MaxPerClass, 5
	if code == cuda.TronMultiClassRun6 {
		value, fallback = opts.MaxRun6, 20
	}
	if value < 0 {
		return int(^uint(0) >> 1) // unlimited
	}
	if value > 0 {
		return value
	}
	return fallback
}

// CollectEvent is emitted for segment starts, progress, recorded hits, and
// completion. It never carries a private key.
type CollectEvent struct {
	Kind     string // "segment", "progress", "recorded", "overflow", "done"
	Segment  int
	Address  string
	Class    string
	Counts   map[string]int
	Hashrate uint64
	Attempts uint64
	Message  string
}

type CollectEmitFunc func(CollectEvent)

// CollectTron runs multi-target Tron vanity collection until every class
// reaches its cap or ctx is canceled (Ctrl+C is a graceful stop; recorded
// hits are already flushed to the output file).
//
// Key independence: all candidates in one CUDA run derive from a single
// initial keypair plus the backend seed, so their private keys are related
// (initial + seed + attempt). Each segment therefore uses a fresh initial
// keypair (and the backend draws a fresh seed per run), records at most one
// hit -- the rarest of the round -- and discards any other hits from the
// same round, which would be related to the recorded key.
func CollectTron(ctx context.Context, opts CollectOptions, emit CollectEmitFunc) error {
	if opts.OutputPath == "" {
		return fmt.Errorf("必须指定输出路径")
	}
	if opts.ProgressIntervalMS <= 0 {
		opts.ProgressIntervalMS = 1000
	}
	// Single GPU only: a segment ends when its device reports a hit round,
	// so a second device without hits would keep the segment (and its
	// keypair) running indefinitely. Default to the first device.
	if len(opts.DeviceIDs) == 0 {
		opts.DeviceIDs = []int{0}
	}
	if len(opts.DeviceIDs) > 1 {
		return fmt.Errorf("collect-tron 仅支持单块 GPU，但传入了 %d 个设备编号", len(opts.DeviceIDs))
	}
	params := collectCUDAParams(ctx, opts.DeviceIDs)

	if dir := filepath.Dir(opts.OutputPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("创建输出目录失败：%w", err)
		}
	}
	out, err := os.OpenFile(opts.OutputPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("打开输出文件失败：%w", err)
	}
	defer out.Close()
	// Best effort: tighten permissions on a pre-existing file. On Windows
	// this only clears the read-only attribute; ACLs are left untouched.
	_ = out.Chmod(0o600)

	counts := make(map[int]int, len(CollectClasses))
	emitCounts := func() map[string]int {
		snapshot := make(map[string]int, len(CollectClasses))
		for _, class := range CollectClasses {
			snapshot[class.Name] = counts[class.Code]
		}
		return snapshot
	}

	total := 0
	for segment := 1; ; segment++ {
		if opts.MaxTotal > 0 && total >= opts.MaxTotal {
			if emit != nil {
				emit(CollectEvent{Kind: "done", Segment: segment - 1, Counts: emitCounts()})
			}
			return nil
		}
		mask := byte(0)
		for _, class := range CollectClasses {
			if counts[class.Code] < opts.capFor(class.Code) {
				mask |= 1 << (class.Code - 1)
			}
		}
		if mask == 0 {
			if emit != nil {
				emit(CollectEvent{Kind: "done", Segment: segment - 1, Counts: emitCounts()})
			}
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}

		keypair, err := provanitycrypto.GenerateKeyPair()
		if err != nil {
			return fmt.Errorf("生成初始密钥对失败：%w", err)
		}
		cfg := cuda.Config{
			PublicKeyHex:       hex.EncodeToString(keypair.PublicKey),
			Mode:               cuda.ModeTronMulti,
			DeviceIDs:          append([]int(nil), opts.DeviceIDs...),
			BatchMultiple:      uint32(params.BatchMultiple),
			WorkSize:           uint32(params.WorkSize),
			ProgressIntervalMS: uint32(opts.ProgressIntervalMS),
			TronMultiClassMask: mask,
		}
		if emit != nil {
			emit(CollectEvent{
				Kind:    "segment",
				Segment: segment,
				Counts:  emitCounts(),
				Message: fmt.Sprintf("批次倍数=%d 工作量=%d", params.BatchMultiple, params.WorkSize),
			})
		}

		var hits []gpu.FoundEvent
		var overflow string
		var runErr error
		err = cuda.Run(ctx, cfg, func(event gpu.Event) bool {
			switch e := event.(type) {
			case gpu.ProgressEvent:
				if emit != nil {
					emit(CollectEvent{Kind: "progress", Segment: segment, Counts: emitCounts(), Hashrate: e.Hashrate, Attempts: e.Attempts})
				}
			case gpu.FoundEvent:
				hits = append(hits, e)
			case gpu.ErrorEvent:
				if e.Code == "multi_hit_overflow" {
					overflow = e.Message
				} else {
					runErr = fmt.Errorf("CUDA 错误 %s：%s", e.Code, e.Message)
					return true
				}
			}
			return false
		})
		if overflow != "" && emit != nil {
			emit(CollectEvent{Kind: "overflow", Segment: segment, Counts: emitCounts(), Message: overflow})
		}
		if len(hits) == 0 {
			wipe(keypair.PrivateKey)
			if ctx.Err() != nil {
				return nil
			}
			if runErr != nil {
				return runErr
			}
			if err != nil {
				return err
			}
			return fmt.Errorf("CUDA 搜索已停止，未命中任何结果")
		}

		// Record only the rarest hit of the round; the rest share this
		// segment's initial keypair and seed, so their private keys would
		// be related to the recorded one.
		best := hits[0]
		for _, hit := range hits[1:] {
			if hit.Score > best.Score {
				best = hit
			}
		}
		address, className, err := recordCollectHit(out, keypair, best, mask)
		wipe(keypair.PrivateKey)
		if err != nil {
			return err
		}
		counts[best.Score]++
		total++
		if emit != nil {
			emit(CollectEvent{Kind: "recorded", Segment: segment, Address: address, Class: className, Counts: emitCounts(), Attempts: best.Attempts})
		}
		if runErr != nil {
			return runErr
		}
		if err != nil && ctx.Err() == nil {
			return err
		}
	}
}

// recordCollectHit finalizes the hit's private key (re-deriving the address
// from it), independently re-classifies the Tron address suffix in Go as a
// cross-check of the kernel's class code, then appends and fsyncs one
// output line. The private key is written only to out.
func recordCollectHit(out *os.File, keypair provanitycrypto.KeyPair, hit gpu.FoundEvent, mask byte) (string, string, error) {
	offset, err := hex.DecodeString(hit.Offset)
	if err != nil {
		return "", "", fmt.Errorf("解码 CUDA 偏移量失败：%w", err)
	}
	addressBytes, err := hex.DecodeString(hit.Address)
	if err != nil {
		return "", "", fmt.Errorf("解码 CUDA 地址失败：%w", err)
	}
	finalized, err := provanitycrypto.Finalize(keypair.PrivateKey, offset, addressBytes)
	if err != nil {
		return "", "", fmt.Errorf("合成拆分密钥失败：%w", err)
	}
	defer wipe(finalized.PrivateKey)

	address, err := provanitycrypto.TronAddressFromEVMAddress(finalized.Address)
	if err != nil {
		return "", "", err
	}
	if got := classifyTronMultiSuffix(address, mask); got != hit.Score {
		return "", "", fmt.Errorf("内核报告 %s 的类别为 %d，但 Go 分类结果为 %d；不予记录", address, hit.Score, got)
	}
	className := collectClassName(hit.Score)
	line := fmt.Sprintf("%s %s %s\n", address, hex.EncodeToString(finalized.PrivateKey), className)
	if _, err := out.WriteString(line); err != nil {
		return "", "", fmt.Errorf("追加写入输出文件失败：%w", err)
	}
	if err := out.Sync(); err != nil {
		return "", "", fmt.Errorf("同步输出文件失败：%w", err)
	}
	return address, className, nil
}

// classifyTronMultiSuffix mirrors the kernel classification
// (pv_tron_multi_classify) on the address's trailing 8 characters: rarest
// enabled class wins, run8 > run7 > abab8 > aaaa4bbbb4 > run6, with the
// run classes falling back to a shorter enabled run.
func classifyTronMultiSuffix(address string, mask byte) int {
	if len(address) < 8 {
		return 0
	}
	d := address[len(address)-8:]
	enabled := func(code int) bool { return mask&(1<<(code-1)) != 0 }

	run := 1
	for i := 7; i > 0 && d[i] == d[i-1]; i-- {
		run++
	}
	if run >= 6 {
		if run >= 8 && enabled(cuda.TronMultiClassRun8) {
			return cuda.TronMultiClassRun8
		}
		if run >= 7 && enabled(cuda.TronMultiClassRun7) {
			return cuda.TronMultiClassRun7
		}
		if enabled(cuda.TronMultiClassRun6) {
			return cuda.TronMultiClassRun6
		}
		return 0
	}
	if enabled(cuda.TronMultiClassABAB8) &&
		d[0] == d[2] && d[2] == d[4] && d[4] == d[6] &&
		d[1] == d[3] && d[3] == d[5] && d[5] == d[7] && d[0] != d[1] {
		return cuda.TronMultiClassABAB8
	}
	if enabled(cuda.TronMultiClassAAAA4BBBB4) &&
		d[0] == d[1] && d[1] == d[2] && d[2] == d[3] &&
		d[4] == d[5] && d[5] == d[6] && d[6] == d[7] && d[0] != d[4] {
		return cuda.TronMultiClassAAAA4BBBB4
	}
	return 0
}

// collectCUDAParams resolves CUDA parameters once for the whole collection
// so restarts never re-autotune: the cached/builtin tuning profile for the
// selected device when available (e.g. saved by `provanity bench`),
// otherwise the baseline defaults.
func collectCUDAParams(ctx context.Context, deviceIDs []int) CUDAParams {
	if devices, err := ProbeDevices(ctx); err == nil {
		if device, ok := selectTuningDevice(devices, deviceIDs); ok {
			if resolution, ok := resolveCUDAProfile(device); ok {
				return resolution.Params
			}
		}
	}
	return completeCUDAParams(CUDAParams{})
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
