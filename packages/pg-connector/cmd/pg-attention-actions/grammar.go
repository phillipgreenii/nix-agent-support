package main

import (
	"fmt"
	"strings"
)

type verb int

const (
	verbShow verb = iota
	verbShowJSON
	verbList
	verbListJSON
	verbRun
)

type command struct {
	verb   verb
	ids    []string
	human  bool
	notify bool
	client string
}

// parseArgs accepts exactly:
//
//	show <id>
//	show --json <id>...
//	list
//	list --json
//	run <id> [--human] [--client <name>] [--notify]   (flags in any order, each once)
//
// Anything else is an error: no abbreviations, no --flag=value, no repeated
// flags, no unknown arguments.
func parseArgs(args []string) (command, error) {
	if len(args) == 0 {
		return command{}, fmt.Errorf("missing verb (show, list or run)")
	}
	switch args[0] {
	case "show":
		rest := args[1:]
		if len(rest) > 0 && rest[0] == "--json" {
			ids := rest[1:]
			if len(ids) == 0 {
				return command{}, fmt.Errorf("show --json needs at least one id")
			}
			if err := checkIDs(ids); err != nil {
				return command{}, err
			}
			return command{verb: verbShowJSON, ids: ids}, nil
		}
		if len(rest) != 1 {
			return command{}, fmt.Errorf("show takes exactly one id")
		}
		if err := checkIDs(rest); err != nil {
			return command{}, err
		}
		return command{verb: verbShow, ids: rest}, nil
	case "list":
		switch {
		case len(args) == 1:
			return command{verb: verbList}, nil
		case len(args) == 2 && args[1] == "--json":
			return command{verb: verbListJSON}, nil
		}
		return command{}, fmt.Errorf("list takes only an optional --json")
	case "run":
		return parseRun(args[1:])
	}
	return command{}, fmt.Errorf("unknown verb %q", args[0])
}

func parseRun(rest []string) (command, error) {
	if len(rest) == 0 {
		return command{}, fmt.Errorf("run needs an id")
	}
	if err := checkIDs(rest[:1]); err != nil {
		return command{}, err
	}
	c := command{verb: verbRun, ids: rest[:1]}
	var sawHuman, sawNotify, sawClient bool
	flags := rest[1:]
	for i := 0; i < len(flags); i++ {
		switch flags[i] {
		case "--human":
			if sawHuman {
				return command{}, fmt.Errorf("repeated flag --human")
			}
			sawHuman, c.human = true, true
		case "--notify":
			if sawNotify {
				return command{}, fmt.Errorf("repeated flag --notify")
			}
			sawNotify, c.notify = true, true
		case "--client":
			if sawClient {
				return command{}, fmt.Errorf("repeated flag --client")
			}
			if i+1 >= len(flags) || flags[i+1] == "" || strings.HasPrefix(flags[i+1], "-") {
				return command{}, fmt.Errorf("--client needs a name")
			}
			sawClient = true
			i++
			c.client = flags[i]
		default:
			return command{}, fmt.Errorf("unknown argument %q", flags[i])
		}
	}
	return c, nil
}

func checkIDs(ids []string) error {
	for _, id := range ids {
		if id == "" || strings.HasPrefix(id, "-") {
			return fmt.Errorf("invalid id %q", id)
		}
	}
	return nil
}
