package cuda

import "github.com/woomai/provanity/internal/gpu"

const MaxDevices = 16
const cudaBackendVersion = "provanity-cuda/4"

// PatternLen matches PROVANITY_CUDA_PATTERN_LEN in the CUDA backend ABI.
const PatternLen = 40

// PatternWildcard is the sentinel byte used inside Config.Pattern to mark
// positions that the kernel must ignore. Mirrors
// PROVANITY_CUDA_PATTERN_WILDCARD in provanity_cuda.h.
const PatternWildcard byte = 0xff

// Tron ABI sizes, mirroring provanity_cuda.h. The prefix ladder holds up to
// TronMaxPrefixLevels nested [lo||hi] address intervals, each two 20-byte
// big-endian bounds.
const (
	TronAddressBytes    = 20
	TronMaxPrefixLevels = 16
	TronMaxSuffixLen    = 8
	TronPrefixLadderLen = TronMaxPrefixLevels * 2 * TronAddressBytes
)

type Mode int32

const (
	ModeLeading    Mode = 0
	ModePattern    Mode = 1
	ModeTronPrefix Mode = 2
	ModeTronSuffix Mode = 3
	// ModeTronMulti records every candidate whose trailing 8 base58 digits
	// form a vanity class (see TronMultiClass* codes); each hit is reported
	// as a FoundEvent with Score set to the class code, and the run stops
	// after the first round containing hits.
	ModeTronMulti Mode = 4
)

// Tron multi-target class codes, mirroring PROVANITY_CUDA_TRON_MULTI_CLASS_*
// in provanity_cuda.h. Higher code = rarer class; the enable-mask bit for a
// class is 1 << (code - 1).
const (
	TronMultiClassRun6        = 1 // last 6 digits identical
	TronMultiClassAAAA4BBBB4  = 2 // last 8 digits AAAABBBB, A != B
	TronMultiClassABAB8       = 3 // last 8 digits ABABABAB, A != B
	TronMultiClassRun7        = 4 // last 7 digits identical
	TronMultiClassRun8        = 5 // last 8 digits identical
	TronMultiClassMaskAll    = 0x1f
	TronMultiHitCapacity     = 4096
)

type Config struct {
	PublicKeyHex string
	Mode         Mode
	Contract     bool
	// Pattern encodes the target for the EVM modes:
	//   ModeLeading: Pattern[0] holds the target nibble (0..15).
	//   ModePattern: Pattern[i] holds the target nibble or PatternWildcard for
	//                unconstrained positions.
	// The Tron modes ignore Pattern and use the dedicated fields below.
	Pattern            [PatternLen]byte
	DeviceIDs          []int
	BatchMultiple      uint32
	ProgressIntervalMS uint32
	WorkSize           uint32
	StopScore          byte

	// ModeTronPrefix: TronPrefixLevels nested intervals packed big-endian as
	// lo(20)||hi(20) per level; the kernel scores the deepest interval that
	// contains the candidate address (= matched characters after 'T').
	TronPrefixLadder [TronPrefixLadderLen]byte
	TronPrefixLevels byte
	// ModeTronSuffix: the target's trailing base58 digit values (index 0 = last
	// character) and the modulus 58^TronSuffixLen used to extract the address
	// tail from value mod 58^N.
	TronSuffixLen    byte
	TronSuffixDigits [TronMaxSuffixLen]byte
	TronSuffixMod    uint64
	// ModeTronMulti: class-enable mask, bit (code - 1) per TronMultiClass*
	// code. Must be non-zero in that mode; ignored by other modes.
	TronMultiClassMask byte
}

type EmitFunc func(gpu.Event) bool
