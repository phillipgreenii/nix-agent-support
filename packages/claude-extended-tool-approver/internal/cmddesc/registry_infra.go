package cmddesc

// Schemas for the infrastructure programs the old docker, vault, killprobe and
// sqlite3 rules decided by name. Each schema states facts about the program
// (which verbs only read, which operand is a name); no verdict lives here.
//
// What is deliberately NOT modeled, and why it abstains:
//
//   - docker global flags that choose a daemon (--context, -H/--host, --config,
//     the --tls* family): which engine is addressed is an operator fact (a
//     target class that is operator-local, never copied into this repository),
//     so a docker command that names one stays an unmodeled flag.
//   - docker run, exec, build, start, stop, rm, rmi, pull, push, cp and the
//     other verbs that run code, change an engine object or move data: the old
//     rule approved several of them by owner or by the command run inside the
//     container; the decision rule has no positive permission for them.
//   - vault verbs that return secret material or mint credentials (read,
//     kv get, token lookup (except -accessor), login): reading a secret value into the session is
//     not positively permitted by any policy.
//   - kill with a real signal: the target pid is not known to belong to this
//     session; only the null signal (-0) is modeled.

// Remote("read") of a named resource is judged Permitted by
// effectpolicy.RemoteMutation, exactly like the pa-monitor and
// claude-code-recorder reads in registry_repo_base.go.

// dockerReadVerb builds a docker subcommand that only reads engine state. The
// engine is addressed through the ambient context, so the implicit effect names
// the docker engine; a flag that selects another daemon is absent from the
// schema and therefore stops interpretation.
func dockerReadVerb(verb, provenance string, flags map[string]FlagSpec, rest OperandRole) CommandSchema {
	return CommandSchema{
		Name:            verb,
		Provenance:      provenance,
		Flags:           flags,
		Positionals:     PositionalSpec{Rest: rest},
		ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "docker-engine"}},
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// dockerSchema: only the verbs the docker CLI describes as listing or
// inspecting: ps, images, logs, inspect, version and info. Every other verb is
// unmodeled.
var dockerSchema = CommandSchema{
	Name:         "docker",
	Provenance:   "docker --help (Docker 29.9.3), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"-h": inert, "--help": inert, "-v": inert, "--version": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		// Only the bare `docker build --help` (usage text); a real build is unmodeled.
		"build": helpOnlyVerb("build", "docker build --help (Docker 29.9.3), this host 2026-12-24: \"Start a build\" usage; only the bare --help form is modeled"),
		"ps": dockerReadVerb("ps", "docker ps --help (Docker 29.9.3), this host 2026-11-28: List containers", map[string]FlagSpec{
			"-a": inert, "--all": inert, "-f": literal1, "--filter": literal1, "--format": literal1,
			"-n": literal1, "--last": literal1, "-l": inert, "--latest": inert,
			"--no-trunc": inert, "-q": inert, "--quiet": inert, "-s": inert, "--size": inert,
		}, Literal),
		"images": dockerReadVerb("images", "docker images --help (Docker 29.9.3), this host 2026-11-28: List images", map[string]FlagSpec{
			"-a": inert, "--all": inert, "--digests": inert, "-f": literal1, "--filter": literal1,
			"--format": literal1, "--no-trunc": inert, "-q": inert, "--quiet": inert, "--tree": inert,
		}, Literal),
		"logs": dockerReadVerb("logs", "docker logs --help (Docker 29.9.3), this host 2026-11-28: Fetch the logs of a container", map[string]FlagSpec{
			"--details": inert, "-f": inert, "--follow": inert, "--since": literal1,
			"-n": literal1, "--tail": literal1, "-t": inert, "--timestamps": inert, "--until": literal1,
		}, Literal),
		"inspect": dockerReadVerb("inspect", "docker inspect --help (Docker 29.9.3), this host 2026-11-28: Return low-level information on Docker objects", map[string]FlagSpec{
			"-f": literal1, "--format": literal1, "-s": inert, "--size": inert, "--type": literal1,
		}, Literal),
		"version": dockerReadVerb("version", "docker version --help (Docker 29.9.3), this host 2026-11-28: Show the Docker version information", map[string]FlagSpec{
			"-f": literal1, "--format": literal1,
		}, Literal),
		"info": dockerReadVerb("info", "docker info --help (Docker 29.9.3), this host 2026-11-28: Display system-wide information", map[string]FlagSpec{
			"-f": literal1, "--format": literal1,
		}, Literal),
	},
}

// vaultReadVerb builds a vault subcommand that only lists metadata or reads a
// non-secret document. The server is addressed through VAULT_ADDR, so the
// implicit effect names the vault server; the HTTP option flags (-address,
// -namespace, -header, ...) that redirect or re-authenticate the request are
// absent from the schema and stop interpretation.
func vaultReadVerb(provenance string, flags map[string]FlagSpec, rest OperandRole) CommandSchema {
	return CommandSchema{
		Provenance:      provenance,
		Flags:           flags,
		Positionals:     PositionalSpec{Rest: rest},
		ImplicitEffects: []ImplicitEffect{{Role: Remote("read"), Target: "vault-server"}},
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    true,
	}
}

// vaultFormat is the one output option the modeled vault verbs share.
var vaultFormat = map[string]FlagSpec{"-format": literal1, "--format": literal1, "-h": inert, "-help": inert, "--help": inert}

// vaultTokenLookupAccessor models `vault token lookup -accessor ACCESSOR` only
// (vault token lookup -h: with -accessor "the output will NOT include the
// token"). Without -accessor the positional is a token, or absent (the session
// token is printed), so the layout then needs two positionals: the first
// (Unmodeled) is skipped only by -accessor, the last is the accessor, and any
// extra positional is Unmodeled.
func vaultTokenLookupAccessor() CommandSchema {
	c := vaultReadVerb("vault token lookup -h (Vault v1.21.4), this host 2026-12-23: -accessor treats the argument as an accessor instead of a token; the output will NOT include the token", mergeFlags(vaultFormat, map[string]FlagSpec{"-accessor": inert}), Unmodeled)
	c.Positionals = PositionalSpec{
		Leading:               []OperandRole{Unmodeled},
		LeadingSkippedByFlags: []string{"-accessor"},
		Trailing:              []OperandRole{Literal},
		Rest:                  Unmodeled,
	}
	return c
}

// vaultSchema: status, version, the metadata listings (kv list, auth list,
// secrets list, policy list, operator raft list-peers), policy read, kv
// metadata get (version metadata, never secret values) and token lookup
// -accessor (token metadata with an empty id). Secret values (read, kv get),
// tokens (token lookup without -accessor, login) and every write verb are
// unmodeled.
var vaultSchema = CommandSchema{
	Name:         "vault",
	Provenance:   "vault -h (Vault v1.21.4), this host 2026-11-28",
	Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert, "-v": inert, "-version": inert, "--version": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"status":  withName("status", vaultReadVerb("vault status -h (Vault v1.21.4), this host 2026-11-28: Prints the current state of Vault including whether it is sealed", vaultFormat, Literal)),
		"version": withName("version", vaultReadVerb("vault version -h (Vault v1.21.4), this host 2026-11-28: Prints the version of this Vault CLI", map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert}, Literal)),
		"kv": {
			Name:         "kv",
			Provenance:   "vault kv -h (Vault v1.21.4), this host 2026-11-28",
			Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert},
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
			Subcommands: map[string]CommandSchema{
				"list": withName("list", vaultReadVerb("vault kv list -h (Vault v1.21.4), this host 2026-11-28: Lists data from Vault's key-value store at the given path", mergeFlags(vaultFormat, map[string]FlagSpec{"-mount": literal1}), Literal)),
				"metadata": {
					Name:         "metadata",
					Provenance:   "vault kv metadata -h (Vault v1.21.4), this host 2026-12-23",
					Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert},
					UnknownFlag:  UnknownFlagInsufficient,
					EndOfOptions: true,
					Subcommands: map[string]CommandSchema{
						"get": withName("get", vaultReadVerb("vault kv metadata get -h (Vault v1.21.4), this host 2026-12-23: Retrieves the metadata from Vault's key-value store at the given key name", mergeFlags(vaultFormat, map[string]FlagSpec{"-mount": literal1}), Literal)),
					},
				},
			},
		},
		"token": {
			Name:         "token",
			Provenance:   "vault token -h (Vault v1.21.4), this host 2026-12-23",
			Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert},
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
			Subcommands: map[string]CommandSchema{
				"lookup": withName("lookup", vaultTokenLookupAccessor()),
			},
		},
		"auth": {
			Name:         "auth",
			Provenance:   "vault auth -h (Vault v1.21.4), this host 2026-11-28",
			Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert},
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
			Subcommands: map[string]CommandSchema{
				"list": withName("list", vaultReadVerb("vault auth list -h (Vault v1.21.4), this host 2026-11-28: Lists the enabled auth methods on the Vault server", mergeFlags(vaultFormat, map[string]FlagSpec{"-detailed": inert}), Literal)),
			},
		},
		"secrets": {
			Name:         "secrets",
			Provenance:   "vault secrets -h (Vault v1.21.4), this host 2026-11-28",
			Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert},
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
			Subcommands: map[string]CommandSchema{
				"list": withName("list", vaultReadVerb("vault secrets list -h (Vault v1.21.4), this host 2026-11-28: Lists the enabled secrets engines on the Vault server", mergeFlags(vaultFormat, map[string]FlagSpec{"-detailed": inert}), Literal)),
			},
		},
		"policy": {
			Name:         "policy",
			Provenance:   "vault policy -h (Vault v1.21.4), this host 2026-11-28",
			Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert},
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
			Subcommands: map[string]CommandSchema{
				"list": withName("list", vaultReadVerb("vault policy list -h (Vault v1.21.4), this host 2026-11-28: Lists the policies installed in Vault", vaultFormat, Literal)),
				"read": withName("read", vaultReadVerb("vault policy read -h (Vault v1.21.4), this host 2026-11-28: Prints the contents and metadata of the Vault policy named NAME", vaultFormat, Literal)),
			},
		},
		"operator": {
			Name:         "operator",
			Provenance:   "vault operator -h (Vault v1.21.4), this host 2026-11-28",
			Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert},
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
			Subcommands: map[string]CommandSchema{
				"raft": {
					Name:         "raft",
					Provenance:   "vault operator raft -h (Vault v1.21.4), this host 2026-11-28",
					Flags:        map[string]FlagSpec{"-h": inert, "-help": inert, "--help": inert},
					UnknownFlag:  UnknownFlagInsufficient,
					EndOfOptions: true,
					Subcommands: map[string]CommandSchema{
						"list-peers": withName("list-peers", vaultReadVerb("vault operator raft list-peers -h (Vault v1.21.4), this host 2026-11-28: Provides the details of all the peers in the Raft cluster", vaultFormat, Literal)),
					},
				},
			},
		},
	},
}

// withName sets the subcommand's Name.
func withName(name string, s CommandSchema) CommandSchema {
	s.Name = name
	return s
}

// killSchema: ONLY the null-signal liveness probe `kill -0 PID...` and the
// signal listing `kill -l|-L`. The null signal "performs its existence and
// permission check WITHOUT sending any actual signal" (kill(2): "If sig is 0,
// then no signal is sent, but existence and permission checks are still
// performed"), so the pid operands are irrelevant to safety and are literals.
// Without -0 or -l the operands are Unmodeled: a real signal to a pid this
// session does not provably own abstains. Any other flag (-9, -TERM, -s, -n)
// is unmodeled and stops interpretation, so `kill -0 -9 PID` also abstains.
var killSchema = CommandSchema{
	Name:       "kill",
	Provenance: "bash builtin `help kill` (bash 5.3) and kill(2) signal 0, this host 2026-11-28",
	Flags: map[string]FlagSpec{
		"-0": inert, "-l": inert, "-L": inert,
	},
	Positionals: PositionalSpec{Rest: Unmodeled, RestOverride: RestOverride{Flags: []string{"-0", "-l", "-L"}, Role: Literal}},
	Stdin:       StdinNever,
	Stdout:      StdoutContent,
	UnknownFlag: UnknownFlagInsufficient,
	// `--` ends options, so `kill -0 -- -1` reads its operand as a pid.
	EndOfOptions: true,
}

// terraform (internal/embeddedspecs/data/terraform.json): only the read-only
// verbs. `terraform -chdir=DIR <verb>` runs the verb in DIR, so -chdir is the
// CommandDir role (the same shape as `git -C`). Modeled verbs and their class:
//
//	plan      a speculative plan: reads the configuration and state, applies
//	          nothing. -out and -generate-config-out create a file.
//	validate  static check of the configuration; touches no remote service.
//	fmt       rewrites files in place unless -check is given, so only the
//	          -check form is approved: its operands (and the implicit ".")
//	          are path reads. Without -check the operands and the implicit
//	          "." are Unmodeled and the call abstains. -write is left
//	          unmodeled, so a `-write` spelling abstains too.
//	show      prints the current state or a saved plan file.
//	output    prints output values from the state.
//	version   prints the version.
//	providers prints the provider requirement tree of the configuration, and
//	          `providers schema -json` prints the provider schemas (it launches
//	          the provider plugins, the same exposure as plan, so it is a read
//	          under the same operator ruling). Only the zero-argument
//	          `terraform providers` (modeled as the "tree" entry) and
//	          `providers schema` are approved: `providers lock` and
//	          `providers mirror` write files and stay unmodeled subcommands,
//	          and a DIR operand abstains.
//
// Everything else (apply, destroy, import, taint, untaint, refresh, state,
// force-unlock, init, get, login, workspace, console, test, ...)
// is an unmodeled subcommand and abstains. `plan` and `show` may run provider
// plugins and read remote state, which the operator ruling for this spec treats as a read.
func terraformVerb(name, provenance string, flags map[string]FlagSpec, pos PositionalSpec, implicit ...ImplicitEffect) CommandSchema {
	if name != "version" {
		flags["-no-color"] = inert
	}
	flags["-help"] = inert
	flags["-h"] = inert
	return CommandSchema{
		Name:            name,
		Provenance:      provenance,
		Flags:           flags,
		Positionals:     pos,
		ImplicitEffects: implicit,
		Stdin:           StdinNever,
		Stdout:          StdoutContent,
		UnknownFlag:     UnknownFlagInsufficient,
		EndOfOptions:    false,
	}
}

var terraformSchema = func() CommandSchema {
	const ver = "terraform v1.17.2, this host 2026-12-24: "
	varFlags := func(m map[string]FlagSpec) map[string]FlagSpec {
		m["-var"] = literal1
		m["-var-file"] = FlagSpec{Arity: ArityOne, Operand: PathRead}
		return m
	}
	cwdRead := ImplicitEffect{Role: PathRead, Target: "."}
	return CommandSchema{
		Name:         "terraform",
		Provenance:   ver + "terraform -help (global options, -chdir=DIR)",
		Flags:        map[string]FlagSpec{"-chdir": {Arity: ArityOne, Operand: CommandDir}, "-help": inert, "-h": inert, "-version": inert},
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: false,
		Subcommands: map[string]CommandSchema{
			"plan": terraformVerb("plan", ver+"terraform plan -help", varFlags(map[string]FlagSpec{
				"-destroy": inert, "-refresh-only": inert, "-minimal-refresh": inert,
				"-refresh": {Arity: ArityBool}, "-replace": literal1, "-target": literal1,
				"-compact-warnings": inert, "-detailed-exitcode": inert, "-input": {Arity: ArityBool},
				"-lock": {Arity: ArityBool}, "-lock-timeout": literal1, "-parallelism": literal1,
				"-out": {Arity: ArityOne, Operand: PathCreate}, "-generate-config-out": {Arity: ArityOne, Operand: PathCreate},
			}), PositionalSpec{}, cwdRead),
			"validate": terraformVerb("validate", ver+"terraform validate -help", varFlags(map[string]FlagSpec{
				"-json": inert, "-no-tests": inert, "-query": inert,
				"-test-directory": {Arity: ArityOne, Operand: PathRead},
			}), PositionalSpec{}, cwdRead),
			"fmt": terraformVerb("fmt", ver+"terraform fmt -help", map[string]FlagSpec{
				"-check": inert, "-diff": inert, "-recursive": inert, "-list": {Arity: ArityBool},
			}, PositionalSpec{Rest: Unmodeled, RestOverride: RestOverride{Flags: []string{"-check"}, Role: PathRead}},
				ImplicitEffect{Role: Unmodeled, Target: ".", WhenNoRestPositionals: true, UnlessFlags: []string{"-check"}},
				ImplicitEffect{Role: PathRead, Target: ".", WhenNoRestPositionals: true, WhenFlags: []string{"-check"}}),
			"show": terraformVerb("show", ver+"terraform show -help", varFlags(map[string]FlagSpec{
				"-json": inert,
			}), PositionalSpec{Rest: PathRead}, cwdRead),
			"output": terraformVerb("output", ver+"terraform output -help", map[string]FlagSpec{
				"-json": inert, "-raw": inert, "-state": {Arity: ArityOne, Operand: PathRead},
			}, PositionalSpec{Rest: Literal}, cwdRead),
			"providers": {
				Name:           "providers",
				Provenance:     ver + "terraform providers -help",
				Flags:          map[string]FlagSpec{"-help": inert, "-h": inert},
				UnknownFlag:    UnknownFlagInsufficient,
				Stdin:          StdinNever,
				Stdout:         StdoutContent,
				BareSubcommand: "tree",
				Subcommands: map[string]CommandSchema{
					"tree": terraformVerb("tree", ver+"terraform providers -help", varFlags(map[string]FlagSpec{
						"-test-directory": {Arity: ArityOne, Operand: PathRead},
					}), PositionalSpec{}, cwdRead),
					"schema": terraformVerb("schema", ver+"terraform providers schema -help", varFlags(map[string]FlagSpec{
						"-json": inert,
					}), PositionalSpec{}, cwdRead),
				},
			},
			"version": terraformVerb("version", ver+"terraform version -help", map[string]FlagSpec{
				"-json": inert,
			}, PositionalSpec{}),
		},
	}
}()

// infraSchemas lists every top-level schema this file adds to
// DefaultRegistry().
func infraSchemas() []CommandSchema {
	return []CommandSchema{dockerSchema, vaultSchema, killSchema, terraformSchema}
}
