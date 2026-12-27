package cmddesc

// gradleSchema: `gradle [option...] [task...]` (gradle --help, Gradle 8.14.9:
// "USAGE: gradlew [option...] [task...]"). Task names are free words the
// checkout's own build scripts define, so the invocation runs checkout code:
// one implicit Exec fact, judged by TrustedCheckoutExec on the working
// directory exactly like bats and go test. Only flags that select output,
// parallelism, caching or logging are modeled. Left unmodeled, so they
// abstain: -I/--init-script (runs a script), -b/--build-file and
// -c/--settings-file (select the script that runs), -p/--project-dir,
// --project-cache-dir, --include-build, -g/--gradle-user-home, -D/-P
// (system and project properties), --write-locks, --update-locks,
// -M/--write-verification-metadata, --export-keys, --refresh-keys, --scan
// (publishes to the network), -t/--continuous and --stop.
var gradleSchema = CommandSchema{
	Name:       "gradle",
	Provenance: "gradle --help (Gradle 8.14.9, nixpkgs ed6469a1edf67078e198fe16bb792bd6e69ad662)",
	Flags: map[string]FlagSpec{
		"-?": inert, "-h": inert, "--help": inert,
		"-a": inert, "--no-rebuild": inert,
		"--build-cache": inert, "--no-build-cache": inert,
		"--configuration-cache": inert, "--no-configuration-cache": inert,
		"--configuration-cache-problems": literal1,
		"--configure-on-demand":          inert, "--no-configure-on-demand": inert,
		"--console":  literal1,
		"--continue": inert, "--no-continue": inert,
		"-d": inert, "--debug": inert,
		"--daemon": inert, "--no-daemon": inert,
		"-F": literal1, "--dependency-verification": literal1,
		"-i": inert, "--info": inert,
		"-m": inert, "--dry-run": inert,
		"--max-workers": literal1,
		"--offline":     inert,
		"--parallel":    inert, "--no-parallel": inert,
		"--priority":        literal1,
		"--problems-report": inert, "--no-problems-report": inert,
		"--profile": inert,
		"-q":        inert, "--quiet": inert,
		"--rerun-tasks": inert,
		"-S":            inert, "--full-stacktrace": inert,
		"-s": inert, "--stacktrace": inert,
		"--no-scan": inert,
		"-V":        inert, "--show-version": inert,
		"-v": inert, "--version": inert,
		"-w": inert, "--warn": inert,
		"--warning-mode": literal1,
		"--watch-fs":     inert, "--no-watch-fs": inert,
		"-x": literal1, "--exclude-task": literal1,
	},
	Positionals:     PositionalSpec{Rest: Literal},
	ImplicitEffects: []ImplicitEffect{{Role: Exec, Target: "gradle"}},
	Stdin:           StdinNever,
	Stdout:          StdoutContent,
	UnknownFlag:     UnknownFlagInsufficient,
	EndOfOptions:    true,
}

// cargoSchema: only the help forms `cargo help <topic>` and
// `cargo <verb> --help` (cargo --help, cargo 1.99.0: "See 'cargo help
// <command>' for more information on a specific command."). The verbs that
// build, run or install are unmodeled and abstain; the verb listed here
// accepts only the bare --help form (helpOnlyVerb).
var cargoSchema = CommandSchema{
	Name:         "cargo",
	Provenance:   "cargo --help (cargo 1.99.0, nixpkgs ed6469a1edf67078e198fe16bb792bd6e69ad662)",
	Flags:        map[string]FlagSpec{},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"help": helpVerb("cargo --help (cargo 1.99.0): \"See 'cargo help <command>' for more information on a specific command.\"; no option is modeled"),
		"test": helpOnlyVerb("test", "cargo test --help (cargo 1.99.0): \"Execute all unit and integration tests and build examples of a local package\"; only the bare --help form is modeled"),
	},
}

// gradleCargoSchemas lists the schemas this file adds to DefaultRegistry().
// ./gradlew is the same schema under the wrapper's basename; a wrapper outside
// the checkout is judged by the same Exec fact and abstains there.
func gradleCargoSchemas() []CommandSchema {
	return []CommandSchema{gradleSchema, renamed(gradleSchema, "gradlew"), cargoSchema}
}
