// pg-attention-actions resolves an attention action id from the operator's
// registry (actions.json) and shows it. This base build owns the strict
// argument grammar, the read-only verbs (show, list) and the registry trust
// anchor; the run verb is parsed here and executed by a later change.
package main

import "os"

// Version is stamped at build time.
var Version = "dev"

func main() {
	reg, regErr := registryPath()
	os.Exit(execute(os.Args[1:], reg, regErr, os.Stdout, os.Stderr))
}
