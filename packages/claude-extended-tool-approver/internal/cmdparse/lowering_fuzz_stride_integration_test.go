//go:build integration

package cmdparse_test

// loweringCorpusSeedStride is the integration-tier stride: every golden corpus
// row is replayed by the claude-extended-tool-approver-integration-tests check
// (-tags integration). The default tier samples (lowering_fuzz_stride_default_test.go).
const loweringCorpusSeedStride = 1
