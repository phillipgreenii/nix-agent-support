package main

import (
	"testing"

	"github.com/phillipgreenii/x/cmdruntest"
)

func TestCmdrunCallsBounded(t *testing.T) {
	cmdruntest.AssertCallsBounded(t, ".")
}
