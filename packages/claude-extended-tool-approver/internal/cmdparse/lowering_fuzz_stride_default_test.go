//go:build !integration

package cmdparse_test

// loweringCorpusSeedStride is the default-tier sampling stride over the golden
// corpus seeds of FuzzCmdparseToEffectgraph: replaying all of them under -race
// cost about a minute and dominated the unit gate. The integration tier
// (lowering_fuzz_stride_integration_test.go) replays every row.
const loweringCorpusSeedStride = 25
