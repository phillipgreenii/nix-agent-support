package cmddesc

// Schemas for the host-administration executables a remote shell line reaches
// over ssh (journalctl, dmesg, systemctl) and for sshpass, which the ssh
// command rule rejects outright. Each is modeled from help text read on this
// host (journalctl and systemctl from systemd 262.2, dmesg from util-linux
// 2.42.4, sshpass from sshpass 1.10 man page). Only the read-only query forms
// are modeled: every flag or subcommand that clears, rotates, vacuums,
// starts, stops or otherwise changes host state is left out, so it stays
// insufficient (abstain), never inert. Long-option abbreviations
// (`--cl` for `--clear`, `--rot` for `--rotate`) are not resolved: the unmodeled
// token abstains, which is the fail-closed direction.

// journalctlSchema: `journalctl [OPTION...] [MATCH...]` queries the journal.
// The Commands group of its --help mixes queries with state changes; the
// state-changing ones (--vacuum-size/-files/-time, --rotate, --flush, --sync,
// --relinquish-var, --smart-relinquish-var, --update-catalog, --setup-keys,
// --force, --interval, --verify-key) and the container/image selectors
// (-M, --image, --image-policy) are deliberately unmodeled. --cursor-file
// "update[s] FILE" so it is a path-modify. -o/--output only picks the output
// mode (a literal).
var journalctlSchema = CommandSchema{
	Name:       "journalctl",
	Provenance: "journalctl --help (systemd 262.2)",
	Flags: map[string]FlagSpec{
		"--system": inert, "--user": inert,
		"-m": inert, "--merge": inert,
		"-D": {Arity: ArityOne, Operand: PathRead}, "--directory": {Arity: ArityOne, Operand: PathRead},
		"-i": {Arity: ArityOne, Operand: PathRead}, "--file": {Arity: ArityOne, Operand: PathRead},
		"--root":      {Arity: ArityOne, Operand: PathRead},
		"--namespace": literal1,
		"-S":          literal1, "--since": literal1,
		"-U": literal1, "--until": literal1,
		"-c": literal1, "--cursor": literal1,
		"--after-cursor": literal1,
		"--cursor-file":  {Arity: ArityOne, Operand: PathModify},
		"-b":             literalOpt, "--boot": literalOpt,
		"-u": literal1, "--unit": literal1,
		"--user-unit":  literal1,
		"--invocation": literal1, "-I": inert,
		"-t": literal1, "--identifier": literal1,
		"-T": literal1, "--exclude-identifier": literal1,
		"-p": literal1, "--priority": literal1,
		"--facility": literal1,
		"-g":         literal1, "--grep": literal1,
		"--case-sensitive": literalOpt,
		"-k":               inert, "--dmesg": inert,
		"-o": literal1, "--output": literal1,
		"--output-fields": literal1,
		"-n":              literalOpt, "--lines": literalOpt,
		"-r": inert, "--reverse": inert,
		"--show-cursor": inert, "--utc": inert,
		"-x": inert, "--catalog": inert,
		"-W": inert, "--no-hostname": inert,
		"--no-full": inert,
		"-a":        inert, "--all": inert,
		"-f": inert, "--follow": inert,
		"--no-tail": inert, "--truncate-newline": inert,
		"-q": inert, "--quiet": inert,
		"--synchronize-on-exit": literal1,
		"--no-pager":            inert,
		"-e":                    inert, "--pager-end": inert,
		"-h": inert, "--help": inert, "--version": inert,
		"-N": inert, "--fields": inert,
		"-F": literal1, "--field": literal1,
		"--list-boots": inert, "--list-invocations": inert,
		"--list-namespaces": inert, "--disk-usage": inert,
		"--verify": inert, "--header": inert,
		"--list-catalog": inert, "--dump-catalog": inert,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// dmesgSchema: `dmesg [options]` displays the kernel ring buffer. -C/--clear
// and -c/--read-clear clear it, -D/-E/-n change console printing: all left
// unmodeled so they (and a combined spelling such as -Tc) stay insufficient.
// -F/-K read a file in place of the ring buffer.
var dmesgSchema = CommandSchema{
	Name:       "dmesg",
	Provenance: "dmesg --help (util-linux 2.42.4)",
	Flags: map[string]FlagSpec{
		"-F": {Arity: ArityOne, Operand: PathRead}, "--file": {Arity: ArityOne, Operand: PathRead},
		"-K": {Arity: ArityOne, Operand: PathRead}, "--kmsg-file": {Arity: ArityOne, Operand: PathRead},
		"-f": literal1, "--facility": literal1,
		"-H": inert, "--human": inert,
		"-J": inert, "--json": inert,
		"-k": inert, "--kernel": inert,
		"-L": literalOpt, "--color": literalOpt,
		"-l": literal1, "--level": literal1,
		"-P": inert, "--nopager": inert,
		"-p": inert, "--force-prefix": inert,
		"-r": inert, "--raw": inert,
		"--noescape": inert,
		"-S":         inert, "--syslog": inert,
		"-s": literal1, "--buffer-size": literal1,
		"-u": inert, "--userspace": inert,
		"-w": inert, "--follow": inert,
		"-W": inert, "--follow-new": inert,
		"-x": inert, "--decode": inert,
		"-d": inert, "--show-delta": inert,
		"-e": inert, "--reltime": inert,
		"-T": inert, "--ctime": inert,
		"-t": inert, "--notime": inert,
		"--time-format": literal1,
		"--since":       literal1, "--until": literal1,
		"-h": inert, "--help": inert,
		"-V": inert, "--version": inert,
	},
	Positionals:  PositionalSpec{Rest: Unmodeled},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// systemctlReadFlags are the systemctl options that only select or format a
// query, taken from `systemctl --help` (systemd 262.2). -H/--host, -M,
// -C, --root, --image, --force, --now, --runtime, --global, --signal and the
// shutdown/boot-loader options are deliberately unmodeled.
func systemctlReadFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"-h": inert, "--help": inert, "--version": inert,
		"--system": inert, "--user": inert,
		"-t": literal1, "--type": literal1,
		"--state": literal1, "--failed": inert,
		"-p": literal1, "--property": literal1,
		"-P": literal1,
		"-a": inert, "--all": inert,
		"-l": inert, "--full": inert,
		"-r": inert, "--recursive": inert,
		"--reverse": inert, "--before": inert, "--after": inert,
		"--with-dependencies": inert,
		"--show-types":        inert, "--value": inert,
		"-q": inert, "--quiet": inert,
		"--no-warn":         inert,
		"--legend":          literal1,
		"--no-pager":        inert,
		"--no-ask-password": inert,
		"-n":                literal1, "--lines": literal1,
		"-o": literal1, "--output": literal1,
		"--plain": inert,
	}
}

func systemctlQuerySchema(verb string) CommandSchema {
	return CommandSchema{
		Name:         verb,
		Provenance:   "systemctl --help (systemd 262.2), verb " + verb,
		Flags:        systemctlReadFlags(),
		Positionals:  PositionalSpec{Rest: Literal},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// systemctlSchema models only the read-only verbs of `systemctl --help`
// (unit, unit-file, job and environment queries). Every other verb (start,
// stop, restart, enable, mask, edit, kill, daemon-reload, reboot, ...) is an
// unmodeled subcommand and abstains.
var systemctlSchema = func() CommandSchema {
	verbs := []string{
		"list-units", "list-automounts", "list-paths", "list-sockets", "list-timers",
		"is-active", "is-failed", "status", "show", "cat", "list-dependencies",
		"list-unit-files", "is-enabled", "get-default", "list-jobs",
		"show-environment", "is-system-running", "list-machines",
	}
	subs := make(map[string]CommandSchema, len(verbs))
	for _, v := range verbs {
		subs[v] = systemctlQuerySchema(v)
	}
	return CommandSchema{
		Name:         "systemctl",
		Provenance:   "systemctl --help (systemd 262.2)",
		Flags:        systemctlReadFlags(),
		Subcommands:  subs,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}()

// sshpassSchema: sshpass(1) feeds a password to the command that follows its
// own options ("The command to run is specified after sshpass' own options").
// Supplying a password non-interactively is the credential handling the ssh
// rule rejects, so every invocation carries one implicit Remote effect in the
// privilege-escalation class (the class sudo, su and doas use), whatever the
// flags: it is a rejection either way. Flags are modeled from the man page;
// -f names a credential file (key material), -p puts the password on the
// command line (literal).
var sshpassSchema = CommandSchema{
	Name:       "sshpass",
	Provenance: "sshpass(1) man page (sshpass 1.10)",
	Flags: map[string]FlagSpec{
		"-p": {Arity: ArityOptionalGlued, Operand: Literal},
		"-f": {Arity: ArityOptionalGlued, Operand: KeyMaterial},
		"-d": {Arity: ArityOptionalGlued, Operand: Literal},
		"-e": literalOpt,
		"-P": literal1,
		"-v": inert,
	},
	Positionals:           PositionalSpec{Rest: Literal},
	ImplicitEffects:       []ImplicitEffect{{Role: Remote("privilege-escalation"), Target: "host"}},
	Stdin:                 StdinNever,
	Stdout:                StdoutNone,
	UnknownFlag:           UnknownFlagInsufficient,
	PositionalsEndOptions: true,
}

// remoteExecSchemas lists the schemas this file adds to DefaultRegistry().
func remoteExecSchemas() []CommandSchema {
	return []CommandSchema{journalctlSchema, dmesgSchema, systemctlSchema, sshpassSchema, qmSchema, ipmitoolSchema}
}

// qmSchema: qm(1), the Proxmox VE virtual machine manager, modeled from the
// official manual page https://pve.proxmox.com/pve-docs/qm.1.html (Proxmox VE
// 9.3.1). Only the read-only query subcommands are modeled: list, status,
// config, pending and showcmd (each documented as a display/get command). Every
// other subcommand (create, set, start, stop, shutdown, destroy, snapshot,
// rollback, migrate, ...) is unmodeled and abstains, and so is `qm guest`
// including `qm guest exec`: its trailing command runs inside the guest, which
// needs a child-argv interpreter the engine does not have for it, so it is left
// unmodeled rather than guessed. The page documents each boolean option as
// `--opt <boolean>` without saying whether the value may be omitted, so a
// boolean is modeled as optional-glued (`--full=1`); a detached value is read
// as a further literal positional, which is harmless on a read-only query.
func qmQuerySchema(verb string, flags map[string]FlagSpec) CommandSchema {
	return CommandSchema{
		Name:         verb,
		Provenance:   "qm(1) manual page, pve.proxmox.com/pve-docs/qm.1.html (Proxmox VE 9.3.1), command qm " + verb,
		Flags:        flags,
		Positionals:  PositionalSpec{Rest: Literal},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

var qmSchema = CommandSchema{
	Name:       "qm",
	Provenance: "qm(1) manual page, pve.proxmox.com/pve-docs/qm.1.html (Proxmox VE 9.3.1)",
	Subcommands: map[string]CommandSchema{
		"list":    qmQuerySchema("list", map[string]FlagSpec{"--full": literalOpt}),
		"status":  qmQuerySchema("status", map[string]FlagSpec{"--verbose": literalOpt}),
		"config":  qmQuerySchema("config", map[string]FlagSpec{"--current": literalOpt, "--snapshot": literal1}),
		"pending": qmQuerySchema("pending", map[string]FlagSpec{}),
		"showcmd": qmQuerySchema("showcmd", map[string]FlagSpec{"--pretty": literalOpt, "--snapshot": literal1}),
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ipmitoolSchema: ipmitool(1), modeled from the upstream manual page source
// https://github.com/ipmitool/ipmitool/blob/master/doc/ipmitool.1.in (read
// 2026-12-23). The page carries no version string; its text mentions 1.8.18 as
// an older release, so it describes a post-1.8.18 tree. Only these read-only
// forms are modeled: sensor list|get, sdr list|elist|type|get, fru print and
// chassis status. Everything else (power, mc, raw, user, lan, sel, sensor
// thresh, sdr dump|fill, fru read|write|edit, chassis power|identify, ...) is
// unmodeled and abstains.
//
// Of the global options only -v (verbosity), -c (CSV output), -h and -V are
// modeled. The connection and credential options (-I, -H, -p, -U, -P, -E, -f,
// -a, -A, -C, -k, -K, -y, -Y, -L, -t, -T, -b, -B, -m, -l, -N, -R, -d, -o, -O,
// -S, -e, -g, -s, -z) are deliberately unmodeled: they choose a remote BMC,
// put a password on the command line or read a credential file, so any of
// them abstains rather than approves.
func ipmitoolReadSchema(path string) CommandSchema {
	return CommandSchema{
		Name:         path,
		Provenance:   "ipmitool(1) manual page source, github.com/ipmitool/ipmitool doc/ipmitool.1.in (master, read 2026-12-23), command ipmitool " + path,
		Flags:        map[string]FlagSpec{"-v": inert, "-c": inert},
		Positionals:  PositionalSpec{Rest: Literal},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

func ipmitoolGroup(name string, verbs ...string) CommandSchema {
	subs := make(map[string]CommandSchema, len(verbs))
	for _, v := range verbs {
		subs[v] = ipmitoolReadSchema(name + " " + v)
	}
	return CommandSchema{
		Name:         name,
		Provenance:   "ipmitool(1) manual page source, github.com/ipmitool/ipmitool doc/ipmitool.1.in (master, read 2026-12-23), command ipmitool " + name,
		Flags:        map[string]FlagSpec{"-v": inert, "-c": inert},
		Subcommands:  subs,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

var ipmitoolSchema = CommandSchema{
	Name:       "ipmitool",
	Provenance: "ipmitool(1) manual page source, github.com/ipmitool/ipmitool doc/ipmitool.1.in (master, read 2026-12-23)",
	Flags: map[string]FlagSpec{
		"-v": inert, "-c": inert, "-h": inert, "-V": inert,
	},
	Subcommands: map[string]CommandSchema{
		"sensor":  ipmitoolGroup("sensor", "list", "get"),
		"sdr":     ipmitoolGroup("sdr", "list", "elist", "type", "get"),
		"fru":     ipmitoolGroup("fru", "print"),
		"chassis": ipmitoolGroup("chassis", "status"),
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}
