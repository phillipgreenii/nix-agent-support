module github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants

go 1.27.4

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder v0.0.0
	github.com/phillipgreenii/x v0.0.0-20261219064005-784974a04a5b
	go.uber.org/goleak v1.3.0
)

require golang.org/x/sync v0.24.0 // indirect

replace github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder => ../pg-claude-code-recorder

replace github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-sqlite => ../pg-sqlite
