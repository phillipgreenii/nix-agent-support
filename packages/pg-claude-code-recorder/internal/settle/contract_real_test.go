package settle_test

import (
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle/settletest"
)

// The contract suites run against the real store through the adapters. The
// store is built in the test's own temporary directory: this external package
// cannot reach package settle's unexported helpers.

func TestStageBookContract_Real(t *testing.T) {
	settletest.RunStageBookContract(t, settletest.RealFactory)
}

func TestFileDirectoryContract_Real(t *testing.T) {
	settletest.RunFileDirectoryContract(t, settletest.RealFactory)
}
