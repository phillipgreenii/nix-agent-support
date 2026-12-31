package cmddesc

import "strings"

// Schemas for the host-administration executables a remote shell line reaches
// over ssh (journalctl, dmesg, systemctl) and for sshpass, which the ssh
// command rule rejects outright. Each is modeled from help text read on this
// host (journalctl and systemctl from systemd 262.2, dmesg from util-linux
// 2.42.4, sshpass from sshpass 1.10 man page). Only the read-only query forms
// are modeled: every flag or subcommand that clears, rotates, vacuums,
// starts, stops or otherwise changes host state is left out, so it stays
// insufficient (abstain), never inert. Long-option abbreviations: journalctl
// and dmesg enable LongOptionPrefix (their option parsers accept a unique
// prefix) and list every long option they do not model in UnmodeledLongFlags,
// so `--cl` (dmesg --clear) and `--rot` (journalctl --rotate) resolve to the
// unmodeled option and abstain, and an ambiguous prefix stays unknown.
// systemctl enables it too (systemd's option parser accepts a unique prefix);
// see systemctlUnmodeledLongFlags.

// journalctlSchema: `journalctl [OPTION...] [MATCH...]` queries the journal.
// The Commands group of its --help mixes queries with state changes; the
// state-changing ones (--vacuum-size/-files/-time, --rotate, --flush, --sync,
// --relinquish-var, --smart-relinquish-var, --update-catalog, --setup-keys,
// --force, --interval, --verify-key) and the container/image selectors
// (-M, --image, --image-policy) are deliberately unmodeled. --cursor-file
// "update[s] FILE" so it is a path-modify. -o/--output only picks the output
// mode (a literal).
//
// LongOptionPrefix: journalctl parses with systemd's option parser, which
// accepts a unique prefix of a long option (an exact name wins, an ambiguous
// prefix is an error; src/shared/options.c). UnmodeledLongFlags is every
// other long option of the "journalctl" namespace in src/journal/journalctl.c
// (systemd main) plus the documented --full, so a prefix that is ambiguous
// with, or resolves to, a state-changing option never resolves to a modeled
// read.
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
	Positionals:      PositionalSpec{Rest: Literal},
	Stdin:            StdinNever,
	Stdout:           StdoutContent,
	UnknownFlag:      UnknownFlagInsufficient,
	EndOfOptions:     true,
	LongOptionPrefix: true,
	UnmodeledLongFlags: []string{
		"--machine", "--image", "--image-policy", "--this-boot", "--full",
		"--interval", "--verify-key", "--force",
		"--vacuum-size", "--vacuum-files", "--vacuum-time",
		"--sync", "--relinquish-var", "--smart-relinquish-var", "--flush",
		"--rotate", "--update-catalog", "--setup-keys", "--new-id128",
		"--introspect-cli",
	},
}

// dmesgSchema: `dmesg [options]` displays the kernel ring buffer. -C/--clear
// and -c/--read-clear clear it, -D/-E/-n change console printing: all left
// unmodeled so they (and a combined spelling such as -Tc) stay insufficient.
// -F/-K read a file in place of the ring buffer.
//
// LongOptionPrefix: dmesg uses getopt_long, which accepts a unique prefix of a
// long option (an exact name wins; an ambiguous prefix is an error).
// UnmodeledLongFlags is the rest of the longopts[] table of
// sys-utils/dmesg.c (util-linux): --clear, --read-clear, --console-level,
// --console-off, --console-on. So `--cl`/`--clea` resolve to --clear and
// abstain, and `--c` (clear, color, console-*, ctime) is ambiguous and abstains.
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
	Positionals:        PositionalSpec{Rest: Unmodeled},
	Stdin:              StdinNever,
	Stdout:             StdoutContent,
	UnknownFlag:        UnknownFlagInsufficient,
	EndOfOptions:       true,
	LongOptionPrefix:   true,
	UnmodeledLongFlags: []string{"--clear", "--read-clear", "--console-level", "--console-off", "--console-on"},
}

// systemctlUnmodeledLongFlags is every long option of systemctl this schema
// does not model. systemctl parses with systemd's option parser, which accepts
// a unique prefix of a long option (an exact name wins, an ambiguous prefix is
// an error; src/shared/options.c). The list is the "systemctl" option
// namespace of src/systemctl/systemctl.c (v262 plus main, so --vendor and
// --wait-timeout are included) together with the common macros it expands
// (--host, --machine, --introspect-cli) and the --log-level/--log-target
// options man/systemctl.xml documents, minus the modeled read-only options in
// systemctlReadFlags. Every state-changing option (--force, --now, --runtime,
// --global, --signal, --kill-*, --no-reload, --root, --image, --host, ...) is
// here, so an abbreviation of one resolves to it and abstains, and a prefix
// shared with a modeled read option stays ambiguous.
var systemctlUnmodeledLongFlags = []string{
	"--boot-loader-entry", "--boot-loader-menu", "--capsule", "--check-inhibitors",
	"--drop-in", "--dry-run", "--fail", "--firmware-setup", "--force", "--global",
	"--host", "--ignore-dependencies", "--ignore-inhibitors", "--image",
	"--image-policy", "--introspect-cli", "--irreversible", "--job-mode",
	"--kernel-cmdline", "--kernel-cmdline-reuse", "--kill-subgroup", "--kill-value",
	"--kill-whom", "--log-level", "--log-target", "--machine", "--marked",
	"--message", "--mkdir", "--no-block", "--no-legend", "--no-reload", "--now",
	"--no-wall", "--preset-mode", "--read-only", "--reboot-argument", "--root",
	"--runtime", "--show-transaction", "--signal", "--stdin", "--timestamp",
	"--vendor", "--verbose", "--wait", "--wait-timeout", "--what", "--when",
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
		Name:               verb,
		Provenance:         "systemctl --help (systemd 262.2), verb " + verb,
		Flags:              systemctlReadFlags(),
		Positionals:        PositionalSpec{Rest: Literal},
		Stdin:              StdinNever,
		Stdout:             StdoutContent,
		UnknownFlag:        UnknownFlagInsufficient,
		EndOfOptions:       true,
		LongOptionPrefix:   true,
		UnmodeledLongFlags: systemctlUnmodeledLongFlags,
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
		Name:               "systemctl",
		Provenance:         "systemctl --help (systemd 262.2)",
		Flags:              systemctlReadFlags(),
		Subcommands:        subs,
		Stdin:              StdinNever,
		Stdout:             StdoutContent,
		UnknownFlag:        UnknownFlagInsufficient,
		EndOfOptions:       true,
		LongOptionPrefix:   true,
		UnmodeledLongFlags: systemctlUnmodeledLongFlags,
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
	return []CommandSchema{journalctlSchema, dmesgSchema, systemctlSchema, sshpassSchema, qmSchema, ipmitoolSchema, pveshSchema, ssacliSchema, iostatSchema, getentSchema, groupsSchema, timedatectlSchema, synopkgSchema, tcSupportSchema, haSchema, forgejoAPISchema, tcSecretsSchema, vmstatSchema, lscpuSchema, vainfoSchema, upowerSchema}
}

// qmSchema: qm(1), the Proxmox VE virtual machine manager, modeled from the
// official manual page https://pve.proxmox.com/pve-docs/qm.1.html (Proxmox VE
// 9.3.1). Only the read-only query subcommands are modeled: list, status,
// config, pending, showcmd and listsnapshot (each documented as a display/get
// command). `qm agent` (an alias for `qm guest cmd`) is deliberately unmodeled,
// including `qm agent <vmid> ping`: the page lists ping beside shutdown,
// suspend-* and fsfreeze-* under one "Execute QEMU Guest Agent commands"
// description and never documents any of them as read-only. Every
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
		// qm listsnapshot <vmid>: "List all snapshots." and takes no options.
		"listsnapshot": qmQuerySchema("listsnapshot", map[string]FlagSpec{}),
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// ssacliProvenance names the evidence for the ssacli schema: the tool's own
// `ssacli help`, `ssacli help show`, `ssacli help target`, `ssacli help
// shorthand` and `ssacli help version` output captured on the Debian package
// ssacli 6.15-11.0 (SSACLI 6.15.11.0 2022-11-01).
const ssacliProvenance = "ssacli help show (SSACLI 6.15.11.0 2022-11-01)"

// ssacliSelectorToken accepts one token of a target selector prefix. Help
// text: "<target> is of format: [controller all|slot=#|serialnumber=#] [array
// all|<id>] [physicaldrive all|allunassigned|[#:]#:#|[#:]#:#-[#:]#:#]
// [ssdphysicaldrive ...] [logicaldrive all|#] [enclosure all|#:#|
// serialnumber=#] [licensekey all|<key>] [ssdinfo] [tapedrive all]", the
// `ch="lab 3"` chassis-name selector of `help show`, and the shorthands of
// `help shorthand` (ctrl, ld, pd, ssdpd, enc). Backplane (`backplane`, `bp`)
// is the target of `help show` examples. A licensekey key is deliberately not
// accepted. Every verb that changes state (add, create, delete, modify,
// remove, rescan, diag, flash, heal, set, clear, the encryption and SED
// verbs) is absent, so it is never accepted.
func ssacliSelectorToken(tok string) bool {
	switch tok {
	case "ctrl", "controller", "all", "allunassigned",
		"array", "ld", "logicaldrive", "pd", "physicaldrive", "ssdpd", "ssdphysicaldrive",
		"enc", "enclosure", "tapedrive", "backplane", "bp", "licensekey":
		return true
	}
	if v, ok := strings.CutPrefix(tok, "slot="); ok {
		return ssacliAlnum(v)
	}
	if v, ok := strings.CutPrefix(tok, "serialnumber="); ok {
		return ssacliAlnum(v)
	}
	if v, ok := strings.CutPrefix(tok, "ch="); ok {
		// the chassis name may hold spaces; no shell or quote metacharacters
		if v == "" {
			return false
		}
		for _, c := range v {
			if c != ' ' && c != '-' && c != '_' && c != '.' && !ssacliAlnumRune(c) {
				return false
			}
		}
		return true
	}
	return ssacliID(tok)
}

func ssacliAlnum(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !ssacliAlnumRune(c) {
			return false
		}
	}
	return true
}

func ssacliAlnumRune(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// ssacliID accepts the id forms of the help text: a number (logicaldrive 5), a
// single array letter (array A), and port/box/bay forms `1:5`, `CN0:2:3` and
// the ranges `1:1-1:4` built from them. A bare word is never an id, so a verb
// the schema does not model is not mistaken for one.
func ssacliID(tok string) bool {
	if len(tok) == 1 && (tok[0] >= 'A' && tok[0] <= 'Z' || tok[0] >= 'a' && tok[0] <= 'z') {
		return true
	}
	allDigits := true
	for _, c := range tok {
		if c < '0' || c > '9' {
			allDigits = false
		}
	}
	if allDigits && tok != "" {
		return true
	}
	if !strings.Contains(tok, ":") {
		return false
	}
	for _, part := range strings.Split(tok, "-") {
		segs := strings.Split(part, ":")
		if len(segs) < 2 || len(segs) > 3 {
			return false
		}
		for _, sg := range segs {
			if !ssacliAlnum(sg) {
				return false
			}
		}
	}
	return true
}

// ssacliShowTail accepts the last token of a read command: the `show` verb or
// one of its parameters from `help show`: config, detail, status, ssdinfo,
// summary, erasepattern=<pattern>, outofband, manufacturingdata, debugtoken.
// Requiring the LAST token to be one of these means a bare target (`ctrl all`)
// or a trailing mutating verb abstains.
func ssacliShowTail(tok string) bool {
	switch tok {
	case "show", "config", "detail", "status", "ssdinfo", "summary", "outofband", "manufacturingdata", "debugtoken":
		return true
	}
	if v, ok := strings.CutPrefix(tok, "erasepattern="); ok {
		switch v {
		case "zero", "random_zero", "random_random_zero", "crypto", "block", "overwrite":
			return true
		}
	}
	return false
}

// ssacliReadToken accepts any token of the middle of a read command: a
// selector token, the `show` verb or a show parameter. No other word is
// accepted, so `ctrl slot=0 modify ... show` or `ctrl all show delete` abstain.
func ssacliReadToken(tok string) bool {
	return ssacliShowTail(tok) || ssacliSelectorToken(tok)
}

func init() {
	allowedLiteralSets["ssacli-read-token"] = ssacliReadToken
	allowedLiteralSets["ssacli-show-tail"] = ssacliShowTail
}

func ssacliTargetSchema(name string) CommandSchema {
	return CommandSchema{
		Name:         name,
		Provenance:   ssacliProvenance + ", target " + name,
		Positionals:  PositionalSpec{Rest: AllowedLiteral("ssacli-read-token"), Trailing: []OperandRole{AllowedLiteral("ssacli-show-tail")}},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// ssacliSchema: ssacli, the HPE Smart Storage Administrator CLI. Modeled from
// its own help output (see ssacliProvenance). Only these forms are modeled:
// `help [keyword...]`, `version`, and `<target> show [config] [detail] ...`
// where the target is a selector prefix introduced by ctrl|controller (the
// help text's target format starts at the controller). The read verb is placed
// after the selector prefix, as ADR 0142 requires: every token must be a
// selector token or a show word, and the last must be a show word. Every
// other verb (add, create, delete, modify, remove, rescan, diag, flash, heal,
// reset, set/clear target, the encryption and SED verbs), a bare target, and
// a bare `show target` is unmodeled and abstains.
var ssacliSchema = CommandSchema{
	Name:       "ssacli",
	Provenance: ssacliProvenance,
	Subcommands: map[string]CommandSchema{
		"ctrl":       ssacliTargetSchema("ctrl"),
		"controller": ssacliTargetSchema("controller"),
		"help": {
			Name:         "help",
			Provenance:   ssacliProvenance + ", command help",
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
		"version": {
			Name:         "version",
			Provenance:   ssacliProvenance + ", command version",
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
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
		"sdr":     ipmitoolGroup("sdr", "list", "elist", "type", "get", "info"),
		"sel":     ipmitoolGroup("sel", "list", "elist", "info"),
		"lan":     ipmitoolGroup("lan", "print"),
		"fru":     ipmitoolGroup("fru", "print"),
		"chassis": ipmitoolGroup("chassis", "status"),
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// pveshReadAPIPath judges the API path operand of `pvesh get` and `pvesh ls`.
// The path is a Proxmox API path (/nodes/<node>/status), not a filesystem
// path, so no path role can classify it, and `pvesh get` can read any API
// path including ones that return secrets (access tickets, tokens, cluster
// and guest configuration). The manual page (pvesh(1), Proxmox VE 9.3.1) does
// not classify paths, so the only safe stance is a CLOSED list of inventory and
// status paths: version, cluster/status, cluster/resources, cluster/tasks,
// nodes, nodes/<node> and nodes/<node>/{status,version,time,tasks,qemu,lxc,
// storage}. These are the paths the retired ssh allowlist's pvesh forms used
// (cluster/status, nodes/<node>/tasks) plus the manual page's own `pvesh get
// /nodes` example and sibling listings. Every other path (access/*,
// cluster/config, cluster/backup, nodes/<node>/qemu/<id>/config, .../agent/*,
// ...) is insufficient. A leading slash is optional, as in the manual page
// examples; no trailing slash, `..`, expansion or glob is accepted; <node> is a
// plain host label.
func pveshReadAPIPath(tok string) bool {
	segs := strings.Split(strings.TrimPrefix(tok, "/"), "/")
	for _, s := range segs {
		if s == "" {
			return false
		}
	}
	switch segs[0] {
	case "version":
		return len(segs) == 1
	case "cluster":
		return len(segs) == 2 && (segs[1] == "status" || segs[1] == "resources" || segs[1] == "tasks")
	case "nodes":
		switch len(segs) {
		case 1:
			return true
		case 2:
			return pveshNodeName(segs[1])
		case 3:
			switch segs[2] {
			case "status", "version", "time", "tasks", "qemu", "lxc", "storage":
				return pveshNodeName(segs[1])
			}
		}
	}
	return false
}

func pveshNodeName(s string) bool {
	if len(s) > 63 || s[0] == '-' {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-':
		default:
			return false
		}
	}
	return true
}

// pveshFormatFlags are the format options the manual page lists for get and
// ls. Booleans are optional-glued, as for qm.
func pveshFormatFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"--output-format": literal1, "--human-readable": literalOpt,
		"--noborder": literalOpt, "--noheader": literalOpt,
		"--quiet": literalOpt, "--noproxy": literalOpt,
	}
}

func pveshReadSchema(verb string) CommandSchema {
	return CommandSchema{
		Name:         verb,
		Provenance:   "pvesh(1) manual page, pve.proxmox.com/pve-docs/pvesh.1.html (Proxmox VE 9.3.1), command pvesh " + verb,
		Flags:        pveshFormatFlags(),
		Positionals:  PositionalSpec{Rest: AllowedLiteral("pvesh-read-api-path")},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// pveshSchema: pvesh(1), the Proxmox VE API shell, modeled from the official
// manual page https://pve.proxmox.com/pve-docs/pvesh.1.html (Proxmox VE 9.3.1).
// Modeled: get and ls (closed API path list, see pveshReadAPIPath, and the
// documented format options) and usage (prints API documentation, reads no
// data). create, set, delete, help and every API-parameter option (`--limit
// 500`, `-console html5`) are unmodeled and abstain: the page documents API
// parameters per path, not as pvesh options. `pvesh --help` is not documented
// on the page, so it is not modeled.
var pveshSchema = CommandSchema{
	Name:       "pvesh",
	Provenance: "pvesh(1) manual page, pve.proxmox.com/pve-docs/pvesh.1.html (Proxmox VE 9.3.1)",
	Subcommands: map[string]CommandSchema{
		"get": pveshReadSchema("get"),
		"ls":  pveshReadSchema("ls"),
		"usage": {
			Name:       "usage",
			Provenance: "pvesh(1) manual page, pve.proxmox.com/pve-docs/pvesh.1.html (Proxmox VE 9.3.1), command pvesh usage",
			Flags: map[string]FlagSpec{
				"--command": literal1, "--returns": literalOpt, "--verbose": literalOpt, "-v": inert,
			},
			Positionals:  PositionalSpec{Rest: Literal},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// iostatSchema: iostat(1) from the sysstat project, modeled from the manual
// page source https://github.com/sysstat/sysstat/blob/master/man/iostat.in
// (master, page dated November 2026; the page carries no version number; the
// Debian rendering https://manpages.debian.org/unstable/sysstat/iostat.1.en.html
// is sysstat 12.7.5). iostat writes its report to stdout and reads kernel
// statistics: the page documents no option that writes a file or runs a
// command (--debuginfo, a debug-build option, prints to stderr). Every
// documented report option is modeled: the report selectors, unit and layout
// switches are inert, -o, -g, -j and --dec take one literal, and -f takes a
// directory that is read. `+f directory`, the optional device list of -p and
// the trailing device, interval and count operands are literal positionals.
// --debuginfo and any undocumented flag stay insufficient.
var iostatSchema = CommandSchema{
	Name:       "iostat",
	Provenance: "iostat(1) manual page source, github.com/sysstat/sysstat man/iostat.in (master, page dated November 2026; Debian sysstat 12.7.5 rendering)",
	Flags: map[string]FlagSpec{
		"-c": inert, "-d": inert, "-h": inert, "-k": inert, "-m": inert, "-G": inert,
		"-N": inert, "-s": inert, "-t": inert, "-U": inert, "-V": inert, "-x": inert,
		"-y": inert, "-z": inert, "-H": inert, "-p": inert,
		"--compact": inert, "--human": inert, "--pretty": inert,
		"--dec": literal1,
		"-f":    {Arity: ArityOne, Operand: PathRead},
		"-j":    literal1, "-o": literal1, "-g": literal1,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// getentReadDatabase judges the database operand of getent. getent(1)
// (man-pages 6.20) lists passwd, group, hosts, ahosts, ahostsv4, ahostsv6,
// networks, protocols, rpc, services, initgroups, aliases, ethers, netgroup,
// shadow and gshadow. shadow and gshadow return password hashes ("pass each
// key in succession to getsgnam(3)", "setspent(3), getspent(3)") and must
// never be approvable. The set is deliberately CLOSED to the name-service
// databases that carry no credential: the account and group lookups (passwd
// and group, the world-readable /etc/passwd and /etc/group data; the hash
// lives in shadow), the host, network, protocol, rpc and service lookups, and
// initgroups. aliases, ethers and netgroup are left out as unneeded rather
// than known unsafe; any database a later glibc adds is excluded by
// construction.
func getentReadDatabase(tok string) bool {
	switch tok {
	case "passwd", "group", "initgroups",
		"hosts", "ahosts", "ahostsv4", "ahostsv6",
		"networks", "protocols", "rpc", "services":
		return true
	}
	return false
}

// getentSchema: getent(1) from glibc 2.44, modeled from `getent --help` read
// on this host and the man-pages 6.20 page
// https://man7.org/linux/man-pages/man1/getent.1.html. The database is the
// first positional (closed set, see getentReadDatabase); every later
// positional is a lookup key. -s/--service overrides the NSS service a
// database is read from (it can name another NSS module), so it is unmodeled
// and abstains.
var getentSchema = CommandSchema{
	Name:       "getent",
	Provenance: "getent --help (glibc 2.44) and getent(1) man-pages 6.20 (man7.org)",
	Flags: map[string]FlagSpec{
		"-A": inert, "--no-addrconfig": inert,
		"-i": inert, "--no-idn": inert,
		"-v": inert, "--verbose": inert,
		"--help": inert, "--usage": inert,
		"-V": inert, "--version": inert,
	},
	Positionals: PositionalSpec{
		Leading:         []OperandRole{AllowedLiteral("getent-read-database")},
		LeadingOptional: true,
		Rest:            Literal,
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// groupsSchema: groups(1) from GNU coreutils 9.12, modeled from `groups --help`
// and the groups(1) man page read on this host. It only prints group
// memberships; its sole options are --help and --version and its operands are
// user names.
var groupsSchema = CommandSchema{
	Name:       "groups",
	Provenance: "groups --help (GNU coreutils 9.12) and groups(1) man page",
	Flags: map[string]FlagSpec{
		"--help": inert, "--version": inert,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// timedatectlFlags are the timedatectl options that only select or format a
// query, from `timedatectl --help` (systemd 262.2) and timedatectl(1).
// -H/--host and -M/--machine (remote or container operation), --monitor (never
// returns) and --adjust-system-clock are deliberately unmodeled.
func timedatectlFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"-h": inert, "--help": inert, "--version": inert,
		"--no-pager": inert, "--no-ask-password": inert,
		"-p": literal1, "--property": literal1,
		"-P":      literal1,
		"--value": inert,
		"-a":      inert, "--all": inert,
	}
}

func timedatectlQuerySchema(verb string) CommandSchema {
	return CommandSchema{
		Name:         verb,
		Provenance:   "timedatectl --help (systemd 262.2) and timedatectl(1), verb " + verb,
		Flags:        timedatectlFlags(),
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// timedatectlSchema models only the five read-only verbs: status (also the
// implied default), show, timesync-status, show-timesync and list-timezones.
// set-time, set-timezone, set-local-rtc, set-ntp, ntp-servers and revert change
// host state and stay unmodeled subcommands, so they abstain.
var timedatectlSchema = func() CommandSchema {
	verbs := []string{"status", "show", "timesync-status", "show-timesync", "list-timezones"}
	subs := make(map[string]CommandSchema, len(verbs))
	for _, v := range verbs {
		subs[v] = timedatectlQuerySchema(v)
	}
	return CommandSchema{
		Name:        "timedatectl",
		Provenance:  "timedatectl --help (systemd 262.2) and timedatectl(1)",
		Flags:       timedatectlFlags(),
		Subcommands: subs,
		// timedatectl(1): "If no command is specified, status is assumed".
		// Zero-argument only, so set-* and unknown verbs never reach status.
		BareSubcommand: "status",
		Stdin:          StdinNever,
		Stdout:         StdoutContent,
		UnknownFlag:    UnknownFlagInsufficient,
		EndOfOptions:   true,
	}
}()

// synopkgSchema models only the read-only forms of `synopkg --help` (Synology
// DSM 7.2.2-72806 Update 11): help, list, status, version, is_onoff, query,
// show and showall. start, stop, restart, resume, pause, start-depend,
// stop-depend, onoffall, install, install_from_server, uninstall, upgradeall
// and the check-update family (checkupdate, checkupdateall, chkupgradepkg, the
// last two of which "decide whether to upgrade" per user settings) change or
// may change host state and stay unmodeled subcommands, so they abstain, as
// does a bare `synopkg`. status, version, is_onoff and query do not parse
// --help (they read it as the package name), so they model no flags and a
// dashed argument abstains. query reads a local .spk path.
func synopkgQuerySchema(verb string, flags map[string]FlagSpec, rest OperandRole) CommandSchema {
	return CommandSchema{
		Name:         verb,
		Provenance:   "synopkg --help (DSM 7.2.2-72806 Update 11), command synopkg " + verb,
		Flags:        flags,
		Positionals:  PositionalSpec{Rest: rest},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

var synopkgSchema = CommandSchema{
	Name:       "synopkg",
	Provenance: "synopkg --help (DSM 7.2.2-72806 Update 11)",
	Flags:      map[string]FlagSpec{"-h": inert, "--help": inert},
	Subcommands: map[string]CommandSchema{
		"help":     synopkgQuerySchema("help", map[string]FlagSpec{}, Literal),
		"list":     synopkgQuerySchema("list", map[string]FlagSpec{"--name": inert, "--depend-on": literal1, "-h": inert, "--help": inert}, Literal),
		"status":   synopkgQuerySchema("status", map[string]FlagSpec{}, Literal),
		"version":  synopkgQuerySchema("version", map[string]FlagSpec{}, Literal),
		"is_onoff": synopkgQuerySchema("is_onoff", map[string]FlagSpec{}, Literal),
		"query":    synopkgQuerySchema("query", map[string]FlagSpec{}, PathRead),
		"show":     synopkgQuerySchema("show", map[string]FlagSpec{"--beta": inert, "--lang": literal1, "-h": inert, "--help": inert}, Literal),
		"showall":  synopkgQuerySchema("showall", map[string]FlagSpec{"--beta": inert, "--no-filter": inert, "--lang": literal1}, Literal),
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// tcSupportQuerySchema is one read-only tc-support subcommand.
func tcSupportQuerySchema(verb string, flags map[string]FlagSpec) CommandSchema {
	return CommandSchema{
		Name:         verb,
		Provenance:   "tc-support Go source, homelab development/tc-support/cmd/tc-support (cobra command definitions), subcommand " + verb,
		Flags:        flags,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// tcSupportSchema: tc-support, the homelab NixOS support tool, modeled from its
// Go source (homelab development/tc-support/cmd/tc-support, cobra definitions;
// bin/tc-support is a wrapper that builds and execs it). Only the subcommands
// the source marks read-only are modeled: status and check (compare the running
// configuration revision with the latest flake revision, ref via --ref),
// reboot-required ("Read-only") and space-report ("Read-only ... Nothing is
// built, copied or deleted"). deploy, verdict and the flags that reach out
// (status/check --remote-machine, which runs ssh; space-report --flake) stay
// unmodeled and abstain.
var tcSupportSchema = CommandSchema{
	Name:       "tc-support",
	Provenance: "tc-support Go source, homelab development/tc-support/cmd/tc-support",
	Flags:      map[string]FlagSpec{"-h": inert, "--help": inert, "--version": inert},
	Subcommands: map[string]CommandSchema{
		"status":          tcSupportQuerySchema("status", map[string]FlagSpec{"--ref": literal1}),
		"check":           tcSupportQuerySchema("check", map[string]FlagSpec{"--ref": literal1}),
		"reboot-required": tcSupportQuerySchema("reboot-required", map[string]FlagSpec{"--json": inert}),
		"space-report": tcSupportQuerySchema("space-report", map[string]FlagSpec{
			"--json": inert, "--machine": literal1,
			"--margin-pct": literal1, "--margin-floor-bytes": literal1,
			"--path": {Arity: ArityOne, Operand: PathRead},
		}),
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// haProvenance names the evidence for the ha schema: the public source of the
// Home Assistant CLI, https://github.com/home-assistant/cli (cmd/root.go,
// cmd/host.go addLogsFlags, cmd/{apps,core,supervisor,host}_{logs,info,stats}.go,
// cmd/info.go, master branch, read 2026-12-24). No ha binary exists on the
// agent host, so no help text was captured; every fact is cited to a cobra
// definition in that source.
const haProvenance = "Home Assistant CLI source, github.com/home-assistant/cli cmd/ (master, read 2026-12-24)"

// haGlobalFlags are the root.go persistent flags that only shape output:
// --raw-json "Output raw JSON from the API", --no-progress "Disable the
// progress spinner" and --log-level "Log level (defaults to warn)". --config,
// --endpoint, --api-token and --hass-source change which file, socket or
// credential the CLI uses and stay unmodeled.
func haGlobalFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"--raw-json": inert, "--no-progress": inert, "--log-level": literal1,
	}
}

func haWith(extra map[string]FlagSpec) map[string]FlagSpec {
	f := haGlobalFlags()
	for k, v := range extra {
		f[k] = v
	}
	return f
}

// haLogsFlags are addLogsFlags (cmd/host.go): --lines/-n, --boot/-b and
// --verbose/-v. --follow/-f never returns and stays unmodeled.
func haLogsFlags() map[string]FlagSpec {
	return haWith(map[string]FlagSpec{
		"--lines": literal1, "-n": literal1,
		"--boot": literal1, "-b": literal1,
		"--verbose": inert, "-v": inert,
	})
}

// haLeaf is one read-only ha leaf command. slugArg is true for the apps
// commands, whose cobra Use is "<verb> [slug]".
func haLeaf(name string, flags map[string]FlagSpec, slugArg bool) CommandSchema {
	c := CommandSchema{
		Name:         name,
		Provenance:   haProvenance + ", command " + name,
		Flags:        flags,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
	if slugArg {
		c.Positionals = PositionalSpec{Rest: Literal}
	}
	return c
}

// haVerbs builds the read-only verbs of one group, each under the aliases the
// CLI source declares.
func haVerbs(slugArg bool, logsFlags map[string]FlagSpec) map[string]CommandSchema {
	subs := map[string]CommandSchema{}
	for _, n := range []string{"logs", "log", "lg"} {
		subs[n] = haLeaf(n, logsFlags, slugArg)
	}
	for _, n := range []string{"info", "in", "inf"} {
		subs[n] = haLeaf(n, haGlobalFlags(), slugArg)
	}
	for _, n := range []string{"stats", "stat", "status", "st"} {
		subs[n] = haLeaf(n, haGlobalFlags(), slugArg)
	}
	return subs
}

func haGroup(name string, subs map[string]CommandSchema) CommandSchema {
	return CommandSchema{
		Name:         name,
		Provenance:   haProvenance + ", group " + name,
		Flags:        haGlobalFlags(),
		Subcommands:  subs,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// haSchema models only read-only ha forms: `ha info`, and logs/info/stats for
// apps (aliases app, addons, addon), core, supervisor and host (plus
// `ha host logs boots|identifiers` and `ha host logs --identifier`). Every
// other verb (start, stop, restart, update, options, reload, reboot, rebuild,
// ...) stays an unmodeled subcommand and abstains. host has no stats verb and
// os, whose subcommands were not read, is not modeled.
var haSchema = func() CommandSchema {
	appsSubs := haVerbs(true, haLogsFlags())
	coreSubs := haVerbs(false, haLogsFlags())
	supSubs := haVerbs(false, haLogsFlags())
	hostSubs := map[string]CommandSchema{}
	// host logs/boots/identifiers are one leaf: boots and identifiers are an
	// optional closed-set first operand (a nested subcommand could not combine
	// with the logs flags or with a bare `ha host logs`).
	hostLogs := haLeaf("logs", haWith(map[string]FlagSpec{
		"--lines": literal1, "-n": literal1, "--boot": literal1, "-b": literal1,
		"--verbose": inert, "-v": inert, "--identifier": literal1, "-t": literal1,
	}), false)
	hostLogs.Positionals = PositionalSpec{
		Leading:         []OperandRole{AllowedLiteral("ha-host-logs-listing")},
		LeadingOptional: true,
	}
	for _, n := range []string{"logs", "log", "lg"} {
		hostSubs[n] = hostLogs
	}
	for _, n := range []string{"info", "in", "inf"} {
		hostSubs[n] = haLeaf(n, haGlobalFlags(), false)
	}
	top := map[string]CommandSchema{
		"info":       haLeaf("info", haGlobalFlags(), false),
		"core":       haGroup("core", coreSubs),
		"supervisor": haGroup("supervisor", supSubs),
		"host":       haGroup("host", hostSubs),
	}
	// `ha apps list` (cmd/addons.go in github.com/home-assistant/cli, "list"
	// subcommand: GET addons) takes no slug.
	appsSubs["list"] = haLeaf("list", haGlobalFlags(), false)
	for _, n := range []string{"apps", "app", "addons", "addon"} {
		top[n] = haGroup(n, appsSubs)
	}
	return CommandSchema{
		Name:         "ha",
		Provenance:   haProvenance,
		Flags:        haGlobalFlags(),
		Subcommands:  top,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}()

// haHostLogsListing accepts the two listing subcommands of `ha host logs`
// and their aliases: boots (list-boots, lb, "Show all boot IDs by offset") and
// identifiers (ids, list-identifiers, li, "Show all syslog identifiers"),
// cmd/host_logs_boots.go and cmd/host_logs_identifiers.go in
// github.com/home-assistant/cli; both are GETs under host/logs.
func haHostLogsListing(tok string) bool {
	switch tok {
	case "boots", "list-boots", "lb", "identifiers", "ids", "list-identifiers", "li":
		return true
	}
	return false
}

// forgejoAPIProvenance names the evidence for the forgejo-api schema: the
// homelab repo's own bin/forgejo-api bash script (subcommand case statement
// and the usage text of its --help | -h | "" branch), read 2026-12-24.
const forgejoAPIProvenance = "homelab bin/forgejo-api script (subcommand case statement and --help usage text), read 2026-12-24"

// forgejoAPIQuery is one read-only forgejo-api subcommand: it only issues GET
// requests against the fixed Forgejo URL set in the script. operands is the
// number of required positionals; rest allows any further literals.
func forgejoAPIQuery(verb string, flags map[string]FlagSpec, operands int, rest bool) CommandSchema {
	c := CommandSchema{
		Name:         verb,
		Provenance:   forgejoAPIProvenance + ", subcommand " + verb,
		Flags:        flags,
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
	for i := 0; i < operands; i++ {
		c.Positionals.Leading = append(c.Positionals.Leading, Literal)
	}
	if rest {
		c.Positionals.Rest = Literal
	}
	return c
}

// forgejoAPISchema models only the read-only subcommands of bin/forgejo-api:
// list-prs, get-pr, get-pr-comments, get-pr-reviews, get-commit-status,
// whoami, get-repo, get-owner and list-runs, which the script implements as
// GET requests (api_call GET or curl without -X POST/PATCH). create-pr,
// create-pr-comment, merge-pr, update-pr, create-mirror, mirror-sync,
// set-visibility and set-mirror-interval send POST or PATCH requests,
// delete-branch runs `git push origin --delete`, and get-run-logs reads log
// files over ssh to the Forgejo host; all of them stay unmodeled subcommands
// and abstain.
var forgejoAPISchema = CommandSchema{
	Name:       "forgejo-api",
	Provenance: forgejoAPIProvenance,
	Flags:      map[string]FlagSpec{"-h": inert, "--help": inert},
	Subcommands: map[string]CommandSchema{
		"list-prs":          forgejoAPIQuery("list-prs", map[string]FlagSpec{"--state": literal1}, 0, false),
		"get-pr":            forgejoAPIQuery("get-pr", nil, 1, false),
		"get-pr-comments":   forgejoAPIQuery("get-pr-comments", nil, 1, false),
		"get-pr-reviews":    forgejoAPIQuery("get-pr-reviews", nil, 1, false),
		"get-commit-status": forgejoAPIQuery("get-commit-status", nil, 1, false),
		"whoami":            forgejoAPIQuery("whoami", nil, 0, false),
		"get-repo":          forgejoAPIQuery("get-repo", nil, 2, false),
		"get-owner":         forgejoAPIQuery("get-owner", nil, 1, false),
		"list-runs":         forgejoAPIQuery("list-runs", nil, 0, true),
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// tcSecretsProvenance names the evidence for the tc-secrets schema: the
// homelab repo's own Go CLI (development/tc-secrets), its --help output and
// the cobra command definitions, read 2026-12-24.
const tcSecretsProvenance = "homelab development/tc-secrets (cobra CLI; tc-secrets --help and per-subcommand --help, internal/cli/auth.go), read 2026-12-24"

// tcSecretsRootFlags are the help flags plus the root persistent flags
// --non-interactive and --role (cmd/tc-secrets/main.go:57-58). Neither reads a
// value nor writes anything: --non-interactive forbids the Bitwarden prompt and
// --role selects which credential cache the command consults, so on the
// modeled forms (help, auth status) they only change which role name is
// printed. They never unlock get/put operands, which stay unmodeled.
func tcSecretsRootFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"-h": inert, "--help": inert,
		"--non-interactive": inert,
		"--role":            literal1,
	}
}

// tcSecretsHelpOnly is a subcommand that models only the help flags and the
// root persistent flags. Any operand or other flag (a secret path, --field,
// --format, --mode, ...) stays unmodeled and abstains.
func tcSecretsHelpOnly(verb string) CommandSchema {
	return CommandSchema{
		Name:         verb,
		Provenance:   tcSecretsProvenance + ", subcommand " + verb + " --help",
		Flags:        tcSecretsRootFlags(),
		Stdin:        StdinNever,
		Positionals:  PositionalSpec{Rest: Unmodeled},
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// tcSecretsSchema models only the help text of tc-secrets and `auth status`.
// `get` (prints secret values, also with --field/--format raw) and `put`
// (writes a secret to Vault or Bitwarden) are modeled for --help only, their
// operands are Unmodeled and abstain. `sync` (creates/updates/deletes
// Bitwarden items), `bootstrap` (caches AppRole credentials), `auth get-token`
// (prints the raw Vault token), `auth login` and `auth clear` (write or delete
// the credential cache) are not modeled at all and abstain.
var tcSecretsSchema = CommandSchema{
	Name:       "tc-secrets",
	Provenance: tcSecretsProvenance,
	Flags:      tcSecretsRootFlags(),
	Subcommands: map[string]CommandSchema{
		"get": tcSecretsHelpOnly("get"),
		"put": tcSecretsHelpOnly("put"),
		"auth": {
			Name:       "auth",
			Provenance: tcSecretsProvenance + ", subcommand auth",
			Flags:      tcSecretsRootFlags(),
			Subcommands: map[string]CommandSchema{
				"status": tcSecretsHelpOnly("status"),
			},
			Stdin:        StdinNever,
			Stdout:       StdoutContent,
			UnknownFlag:  UnknownFlagInsufficient,
			EndOfOptions: true,
		},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// vmstatSchema: vmstat(8) from procps-ng, modeled from `vmstat --help`
// (procps-ng, read 2026-12-31). Every option reports kernel statistics to
// stdout; -p takes a partition name and -S a unit character (both literal);
// the trailing delay and count are literal positionals. Nothing writes a file
// or runs a command.
var vmstatSchema = CommandSchema{
	Name:       "vmstat",
	Provenance: "vmstat --help (procps-ng, read 2026-12-31)",
	Flags: map[string]FlagSpec{
		"-a": inert, "--active": inert, "-f": inert, "--forks": inert,
		"-m": inert, "--slabs": inert, "-n": inert, "--one-header": inert,
		"-s": inert, "--stats": inert, "-d": inert, "--disk": inert,
		"-D": inert, "--disk-sum": inert, "-w": inert, "--wide": inert,
		"-t": inert, "--timestamp": inert, "-y": inert, "--no-first": inert,
		"-h": inert, "--help": inert, "-V": inert, "--version": inert,
		"-p": literal1, "--partition": literal1, "-S": literal1, "--unit": literal1,
	},
	Positionals:  PositionalSpec{Rest: Literal},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// lscpuSchema: lscpu(1) from util-linux, modeled from `lscpu --help`
// (util-linux, read 2026-12-31). It prints CPU topology to stdout. -s/--sysroot
// (alternate system root to read) and every undocumented flag stay
// insufficient.
var lscpuSchema = CommandSchema{
	Name:       "lscpu",
	Provenance: "lscpu --help (util-linux, read 2026-12-31)",
	Flags: map[string]FlagSpec{
		"-a": inert, "--all": inert, "-b": inert, "--online": inert,
		"-B": inert, "--bytes": inert, "-c": inert, "--offline": inert,
		"-J": inert, "--json": inert, "-r": inert, "--raw": inert,
		"-x": inert, "--hex": inert, "-y": inert, "--physical": inert,
		"--output-all": inert, "-H": inert, "--list-columns": inert,
		"-h": inert, "--help": inert, "-V": inert, "--version": inert,
		"-C": literalOpt, "--caches": literalOpt,
		"-e": literalOpt, "--extended": literalOpt,
		"-p": literalOpt, "--parse": literalOpt,
		"--annotate": literalOpt, "--hierarchic": literalOpt, "--arm-id": literalOpt,
		"--arm-model": literal1,
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// vainfoSchema: vainfo (libva-utils) prints the VA-API driver capabilities.
// No vainfo binary or man page exists on the agent host, so only the bare
// invocation the retired ssh allowlist approved is modeled; every flag
// (--display, --device, --driver and the rest) and operand stays
// insufficient.
var vainfoSchema = CommandSchema{
	Name:         "vainfo",
	Provenance:   "libva-utils vainfo; bare invocation only (no binary on the agent host; modeled from the retired ssh allowlist entry)",
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}

// upowerSchema: upower (UPower client) prints power-device state. No upower
// binary or man page exists on the agent host, so only the bare invocation the
// retired ssh allowlist approved is modeled; every flag and operand stays
// insufficient.
var upowerSchema = CommandSchema{
	Name:         "upower",
	Provenance:   "upower client; bare invocation only (no binary on the agent host; modeled from the retired ssh allowlist entry)",
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}
