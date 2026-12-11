module github.com/phillipgreenii/pg-gwm

go 1.26.10

require github.com/phillipgreenii/x v0.0.0-20261202200524-ad890dd75e82

require github.com/BurntSushi/toml v1.6.0

require gopkg.in/yaml.v3 v3.0.1 // indirect

// alert-rules is the shared alert rule reader (the metrics test reads the native rule file).
require github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules v0.0.0

replace github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules => ../alert-rules
