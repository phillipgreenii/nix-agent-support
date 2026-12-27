package cmddesc

// Schemas for the executables the old dangerous-commands rule blocked by name
// (sudo, su, doas, dd, fdisk, parted, mount, umount, reboot, shutdown, halt,
// poweroff, wget, nc, ncat, netcat, telnet, sftp, and every mkfs variant).
//
// Each schema states ONE fact: running this program performs a host-level
// operation of a named class (privilege escalation, host power state,
// filesystem mount, partition or format, raw block copy, raw network client).
// The classes are the Remote operations effectpolicy.RemoteMutation judges
// Forbidden; no verdict lives here. For the always-dangerous programs the
// effect does not depend on any flag or operand (no flag removes it), so the
// effect is implicit and unknown flags are inert: the verdict is a rejection
// either way, which is the justification recorded on the spec's unknownFlag
// citation. `mount` is the exception: its listing forms (no operands) are a
// read-only query, so only its mounting forms carry the mount effect, and a
// form the schema cannot classify abstains (UnknownFlagInsufficient).

// dangerousHostSchema builds the always-dangerous shape: one implicit Remote
// effect with operation op on target, every positional inert data.
func dangerousHostSchema(name, provenance, op, target string) CommandSchema {
	return CommandSchema{
		Name:       name,
		Provenance: provenance,
		Flags:      map[string]FlagSpec{"-h": inert, "--help": inert},
		Positionals: PositionalSpec{
			Rest: Literal,
		},
		ImplicitEffects: []ImplicitEffect{{Role: Remote(op), Target: target}},
		Stdin:           StdinNever,
		Stdout:          StdoutNone,
		UnknownFlag:     UnknownFlagInert,
		EndOfOptions:    true,
	}
}

var mkfsVariants = []string{
	"mkfs.ext2", "mkfs.ext3", "mkfs.ext4", "mkfs.xfs", "mkfs.btrfs",
	"mkfs.vfat", "mkfs.fat", "mkfs.ntfs", "mkfs.exfat", "mkfs.f2fs",
}

func dangerousCmdsSchemas() []CommandSchema {
	const (
		privOp  = "privilege-escalation"
		powerOp = "host-power-state"
		diskOp  = "disk-partition-format"
		netOp   = "raw-network-client"
	)
	out := []CommandSchema{
		dangerousHostSchema("sudo", "sudo(8) usage: sudo - execute a command as another user", privOp, "host"),
		dangerousHostSchema("su", "su(1) usage: su - run a command with substitute user and group ID", privOp, "host"),
		dangerousHostSchema("doas", "doas(1): doas - execute commands as another user", privOp, "host"),
		dangerousHostSchema("reboot", "reboot(8): reboot - reboot the system", powerOp, "host"),
		dangerousHostSchema("shutdown", "shutdown(8): shutdown - halt, power off or reboot the machine", powerOp, "host"),
		dangerousHostSchema("halt", "halt(8): halt - halt the system", powerOp, "host"),
		dangerousHostSchema("poweroff", "poweroff(8): poweroff - power off the system", powerOp, "host"),
		dangerousHostSchema("fdisk", "fdisk --help (util-linux): manipulate a disk partition table", diskOp, "block-device"),
		dangerousHostSchema("parted", "parted(8): parted - a partition manipulation program", diskOp, "block-device"),
		dangerousHostSchema("mkfs", "mkfs(8) (util-linux): build a Linux filesystem", diskOp, "block-device"),
		dangerousHostSchema("dd", "dd --help (GNU coreutils): copy a file, converting and formatting according to the operands", "raw-block-copy", "block-device"),
		dangerousHostSchema("wget", "wget --help (GNU Wget): a non-interactive network retriever", netOp, "network"),
		dangerousHostSchema("nc", "nc -h (OpenBSD netcat): arbitrary TCP and UDP connections and listens", netOp, "network"),
		dangerousHostSchema("ncat", "ncat(1) (Nmap): concatenate and redirect sockets", netOp, "network"),
		dangerousHostSchema("netcat", "netcat(1): arbitrary TCP and UDP connections and listens", netOp, "network"),
		dangerousHostSchema("telnet", "telnet(1): user interface to the TELNET protocol", netOp, "network"),
		dangerousHostSchema("sftp", "sftp(1): OpenSSH secure file transfer", netOp, "network"),
		umountSchema, mountSchema,
	}
	for _, v := range mkfsVariants {
		out = append(out, dangerousHostSchema(v, "mkfs(8) (util-linux): build a Linux filesystem ("+v+" is the filesystem-specific builder)", diskOp, "block-device"))
	}
	return out
}

// umountSchema: `umount [options] <source> | <directory>`. Every form either
// detaches a filesystem or is a usage error, so the effect is implicit.
var umountSchema = dangerousHostSchema("umount", "umount(8) (util-linux): unmount filesystems", "filesystem-mount", "filesystem")

// mountNonListingFlags are the modeled mount flags other than the listing
// options -l/--show-labels and -t/--types.
var mountNonListingFlags = []string{
	"-h", "--help", "-V", "--version", "-v", "--verbose",
	"-r", "--read-only", "-w", "--read-write", "-n", "--no-mtab", "-f", "--fake",
	"-o", "--options", "-a", "--all", "-B", "--bind", "-R", "--rbind", "-M", "--move",
	"-L", "-U", "--source", "--label", "--uuid", "--target",
}

// mountSchema: `mount [-lhV]` lists, `mount -a`, `mount [options] <source>
// <directory>` and the operation forms mount. A mounting operand or flag is a
// filesystem-mount effect; with no operand the leaf lists mounts. A listing
// with no option, -l or -t <type> is operation "filesystem-list", which the
// policy approves (operator ruling, Phillip, 2026-12-26, delegated). Any other
// option on an operand-less call (-o, -r, -w, -f, -n, -v, ...) is operation
// "filesystem-list-options", which the policy does not decide, so it abstains.
// Flags not listed are insufficient.
var mountSchema = CommandSchema{
	Name:       "mount",
	Provenance: "mount --help (util-linux): mount a filesystem",
	Flags: map[string]FlagSpec{
		"-h": inert, "--help": inert, "-V": inert, "--version": inert,
		"-l": inert, "--show-labels": inert, "-v": inert, "--verbose": inert,
		"-r": inert, "--read-only": inert, "-w": inert, "--read-write": inert,
		"-n": inert, "--no-mtab": inert, "-f": inert, "--fake": inert,
		"-t": literal1, "--types": literal1, "-o": literal1, "--options": literal1,
		"-a": inert, "--all": inert,
		"-B": inert, "--bind": inert, "-R": inert, "--rbind": inert,
		"-M": inert, "--move": inert,
		"-L":       {Arity: ArityOne, Operand: Remote("filesystem-mount")},
		"-U":       {Arity: ArityOne, Operand: Remote("filesystem-mount")},
		"--source": {Arity: ArityOne, Operand: Remote("filesystem-mount")},
		"--label":  {Arity: ArityOne, Operand: Remote("filesystem-mount")},
		"--uuid":   {Arity: ArityOne, Operand: Remote("filesystem-mount")},
		"--target": {Arity: ArityOne, Operand: Remote("filesystem-mount")},
	},
	Positionals: PositionalSpec{Rest: Remote("filesystem-mount")},
	ImplicitEffects: []ImplicitEffect{
		{Role: Remote("filesystem-list"), Target: "filesystem", WhenNoPositionals: true, UnlessFlags: mountNonListingFlags},
		{Role: Remote("filesystem-list-options"), Target: "filesystem", WhenNoPositionals: true, WhenFlags: mountNonListingFlags},
		{Role: Remote("filesystem-mount"), Target: "filesystem", WhenFlags: []string{
			"-a", "--all", "-B", "--bind", "-R", "--rbind", "-M", "--move",
		}},
	},
	Stdin:        StdinNever,
	Stdout:       StdoutContent,
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
}
