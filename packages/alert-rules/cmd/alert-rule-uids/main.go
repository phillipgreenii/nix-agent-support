// Command alert-rule-uids prints the rule uids of an alert rule file, one per
// line in file order, through the shared rule reader. With --delete it prints
// the deleteRules uids instead. The flake checks that compare a package's rule
// uids with a registration list call it, so they read both rule file formats
// the same way the Go tests do.
//
// Exit codes: 0 success, 2 usage error or an unreadable or invalid file.
package main

import (
	"fmt"
	"io"
	"os"

	alertrules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	del := false
	if len(args) > 0 && args[0] == "--delete" {
		del = true
		args = args[1:]
	}
	engine := ""
	if len(args) > 1 && args[0] == "--engine" {
		engine = args[1]
		args = args[2:]
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: alert-rule-uids [--delete | --engine <prometheus|loki>] <rule-file>")
		return 2
	}
	var uids []string
	if del {
		var err error
		if uids, err = alertrules.ReadDeleteFile(args[0]); err != nil {
			fmt.Fprintln(stderr, "alert-rule-uids:", err)
			return 2
		}
	} else {
		var opts []alertrules.Option
		if engine != "" {
			opts = append(opts, alertrules.WithEngine(engine))
		}
		rules, err := alertrules.ReadFile(args[0], opts...)
		if err != nil {
			fmt.Fprintln(stderr, "alert-rule-uids:", err)
			return 2
		}
		for _, r := range rules {
			uids = append(uids, r.UID)
		}
	}
	for _, u := range uids {
		fmt.Fprintln(stdout, u)
	}
	return 0
}
