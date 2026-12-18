package cmddesc

import "strings"

// pg2-cjfpy.1: the `pb` CLI the claude-marketplace/pb plugin (its /drain-beads,
// /unblock-human-beads and /unstick-beads commands and its drain-one,
// drain-stuck and pb-gate-lifecycle skills) instructs an agent to run -- `pb drain isolate`,
// `pb drain reclaim` (pg2-qeod7), `pb gate create`, `pb gate check` and
// `pb gate attach-verified-child`, plus `pb actor --role <r> [--scratchpad <path>]`
// (pg2-28vjm), which prints the session's actor id.
//
// Operator ruling (Phillip, 2026-10-04, parent epic pg2-cjfpy, verbatim): "for
// pb *, any command which is supposed to work as part of a skill should be
// autoapproved". ADR 0075 R5: approve, never ask.
//
// # Effect model (facts only; no new policy)
//
// Every pb verb below declares NO effect at all: a `pb` invocation is modeled
// as a command whose flags are inert literals (a bead id, a repo key, a sha,
// a title). That is deliberate, and it is the same model pg2-cjfpy.3 chose for
// `pn`/`pnwf` (registry_repo_base.go): pb is invoked by the drain orchestrator
// with its working directory at the pn-workspace root (or a canonical clone),
// and the directory it acts on arrives as a `--repo` ABSOLUTE PATH to a
// sibling canonical clone, so a path-write fact on it would be judged against
// a project root that never contains it and abstain on every real invocation.
//
// Effects pb performs that this model cannot see are STATED here, not hidden:
//   - `pb drain isolate` runs `git worktree add` / `git branch` against the
//     canonical clone named by `--repo`, creating `.worktrees/<bead>` on
//     `drain/<bead>` there (it reuses an existing one, and never forces or
//     clears anything: exit 3 on conflicting state). It also runs
//     `pg-hooks status --porcelain`, read-only. ADR 0075 R2 puts members of the
//     same pn workspace inside the repo-trust boundary.
//   - `pb drain reclaim` runs against the canonical clone named by `--repo`:
//     it removes the bead's isolation worktree with `wtdone` (never forced)
//     only when the tree is clean and the branch holds zero commits the primary
//     branch lacks, and adds a clean-up note with `bd comment --actor`. Left
//     alone otherwise. Like `isolate`, the path and actor are inert literals.
//   - `pb gate create` and `pb gate attach-verified-child` WRITE to the shared
//     beads tracker (they shell out to `bd create` / `bd update` /
//     `bd dep add` / `bd comment`) and read git patch-ids. The beads write is
//     deliberately NOT declared as a Remote("mutate") effect: how the
//     remote-mutation judgment treats a beads write is exactly the policy
//     question pg2-cjfpy.2 owns for `bd` itself, and declaring it here would
//     make pb's approval depend on that unlanded decision instead of on the
//     R5 ruling above.
//   - `pb gate attach-verified-child --body-file F` READS the file F and writes
//     its text into the new bead's description. It is modeled as an inert
//     literal, not a PathRead, for the same reason as the rest of this model: F
//     is a scratch file the orchestrator wrote moments earlier (often outside
//     the project root), so a path-read fact would abstain on every real
//     invocation of the documented form. The read is stated here, not hidden.
//   - `pb actor` reads $CLAUDE_SESSION_ID / $CLAUDE_CODE_SESSION_ID and, with
//     `--scratchpad`, PARSES the given path string for a UUID (it never touches the
//     path on disk); it prints one line and writes nothing. Both flags are inert
//     literals.
//   - `pb gate check` resolves (closes) or converts `pn:applied` gate beads
//     whose change has been applied; with `--dry-run` it changes nothing.
//
// Deliberately ABSENT (unmodeled -> abstain): `pb gate check --stale-handler`,
// `--stale-after`, `--last-n` and `--strict` (no skill or command instructs
// them; `--stale-handler close` closes beads), `pb completion` (writes shell
// scripts) and `pb help <topic>`. A stray positional on any verb is
// Unmodeled, so it is insufficient.
//
// `pb unstick {prepare,batch,marker,report,withdraw-orphans}` (the deterministic stages of the
// /unstick-beads sweep, including its finished-epic candidate lists and E<NN>
// batches) are modeled below in the same inert-literal way: prepare allocates a
// fresh work directory (default /tmp/bead-unstick-<date>[-N], or --workdir),
// exports the bead database and reads `bd ready`; batch writes batches/<name> and
// facts/<name>.json inside --workdir; marker prints one marker line (and with
// --check reads marker lines from stdin, so it declares StdinAlways); report
// re-exports the bead database into --workdir and prints the report. Their
// writes are scratch files under the work directory and beads bookkeeping, the
// same class as the pb gate verbs, and --root/--workdir are inert literals for the
// reason given above (the directory the sweep names is not the project root).
// Flags and synopses were verified against the host's installed binary
// (`pb --help`, `pb drain isolate --help`, `pb gate {create,check,
// attach-verified-child} --help`; pb version 0.0.0-b674b6b9, 2026-10-05) and
// are cited per fact in internal/embeddedspecs/data/pb.json.

// pbLeaf builds one pb leaf verb. extra flags are merged over -h/--help. A
// positional is never expected, so Rest is Unmodeled (any operand makes the
// interpretation insufficient).
func pbLeaf(path string, extra map[string]FlagSpec) CommandSchema {
	return CommandSchema{
		Name:         path[strings.LastIndex(path, " ")+1:],
		Provenance:   "pb " + path + " --help (pb 0.0.0-b674b6b9, this host 2026-10-05)",
		Flags:        mergeFlags(map[string]FlagSpec{"-h": inert, "--help": inert}, extra),
		Positionals:  PositionalSpec{Rest: Unmodeled},
		Stdin:        StdinNever,
		Stdout:       StdoutMetadata,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
}

// pbDrainReclaim is `pb drain reclaim` (pg2-qeod7). Its provenance names the
// packages/pb source build, not the 0.0.0-b674b6b9 host binary pbLeaf cites,
// because that binary predates the verb.
func pbDrainReclaim() CommandSchema {
	s := pbLeaf("drain reclaim", map[string]FlagSpec{
		"--bead": literal1, "--repo": literal1, "--actor": literal1,
		"--branch": literal1, "--git-timeout": literal1, "--json": inert,
		"--dir": literal1, "--reason": literal1, "--comment-only": inert,
	})
	s.Provenance = "pb drain reclaim --help (pb built from packages/pb at pg2-v3hsj 9c84d17a3, 2026-10-22)"
	return s
}

// pbDrainClaimNext is `pb drain claim-next`. Like drain reclaim it post-dates the
// 0.0.0-b674b6b9 host binary, so its provenance names the packages/pb source.
// --dir is the bd -C target directory (an inert literal, as --repo is above);
// the verb claims a bead through bd but declares no effect, per the model above.
func pbDrainClaimNext() CommandSchema {
	s := pbLeaf("drain claim-next", map[string]FlagSpec{
		"--actor": literal1, "--dir": literal1, "--ready-arg": literal1,
		"--skip": literal1, "--retries": literal1, "--json": inert,
		"--descendant-of": literal1, "--label": literal1, "--priority": literal1,
		"--parent": literal1, "--type": literal1, "--scratchpad": literal1,
	})
	s.Provenance = "pb drain claim-next --help (pb built from packages/pb, cmd/pb/drain_claim_next.go, 2026-12-01)"
	return s
}

// pbDrainStart is `pb drain start`. Like claim-next it post-dates the host binary,
// so its provenance names the packages/pb source. --scratchpad and --dir are
// inert path literals; --detail is one plain token (free text cannot pass the
// live rule, so it is never a sentence); the verb declares no effect.
func pbDrainStart() CommandSchema {
	s := pbLeaf("drain start", map[string]FlagSpec{
		"--scratchpad": literal1, "--detail": literal1, "--prime": inert,
		"--dir": literal1, "--json": inert,
	})
	s.Provenance = "pb drain start --help (pb built from packages/pb, cmd/pb/drain_start.go, 2026-12-03)"
	return s
}

// pbDrainShow is `pb drain show` (read-only projection of a claimed bead).
func pbDrainShow() CommandSchema {
	s := pbLeaf("drain show", map[string]FlagSpec{
		"--bead": literal1, "--actor": literal1, "--probe": inert, "--design": inert,
		"--dir": literal1, "--json": inert,
	})
	s.Provenance = "pb drain show --help (pb built from packages/pb, cmd/pb/drain_show.go, 2026-12-03)"
	return s
}

// pbDrainRenew is `pb drain renew` (renews the bead's pg-gwm lease).
func pbDrainRenew() CommandSchema {
	s := pbLeaf("drain renew", map[string]FlagSpec{
		"--bead": literal1, "--repo": literal1, "--isolation": literal1, "--json": inert,
	})
	s.Provenance = "pb drain renew --help (pb built from packages/pb, cmd/pb/drain_renew.go, 2026-12-03)"
	return s
}

// pbDrainContainerHit is `pb drain container-hit` (the container-guard response).
func pbDrainContainerHit() CommandSchema {
	s := pbLeaf("drain container-hit", map[string]FlagSpec{
		"--bead": literal1, "--actor": literal1, "--scratchpad": literal1,
		"--dir": literal1, "--json": inert,
	})
	s.Provenance = "pb drain container-hit --help (pb built from packages/pb, cmd/pb/drain_container_hit.go, 2026-12-03)"
	return s
}

// pbDrainVerifyLanded is `pb drain verify-landed` (read-only landing check).
func pbDrainVerifyLanded() CommandSchema {
	s := pbLeaf("drain verify-landed", map[string]FlagSpec{
		"--repo": literal1, "--sha": literal1, "--pr": literal1, "--slug": literal1,
		"--branch": literal1, "--json": inert,
	})
	s.Provenance = "pb drain verify-landed --help (pb built from packages/pb, cmd/pb/drain_verify_landed.go, 2026-12-03)"
	return s
}

// pbDrainBrief is `pb drain brief` (prints the pointer brief; free text only
// through --note-file, a path).
func pbDrainBrief() CommandSchema {
	s := pbLeaf("drain brief", map[string]FlagSpec{
		"--role": literal1, "--bead": literal1, "--repo": literal1, "--worktree": literal1,
		"--branch": literal1, "--doc": literal1, "--precommit": literal1, "--leased": inert,
		"--set": inert, "--note-file": literal1, "--triager-answer": inert,
		"--release-policy": literal1, "--push-authority": literal1, "--json": inert,
	})
	s.Provenance = "pb drain brief --help (pb built from packages/pb, cmd/pb/drain_brief.go, 2026-12-03)"
	return s
}

// pbDrainStampCheck is `pb drain stamp-check` (read-only stamp comparison).
func pbDrainStampCheck() CommandSchema {
	s := pbLeaf("drain stamp-check", map[string]FlagSpec{
		"--bead": literal1, "--dir": literal1, "--json": inert,
	})
	s.Provenance = "pb drain stamp-check --help (pb built from packages/pb, cmd/pb/drain_stamp.go, 2026-12-03)"
	return s
}

// pbDrainStampRefuse is `pb drain stamp-refuse` (defers and releases a packet
// whose stamp check refused).
func pbDrainStampRefuse() CommandSchema {
	s := pbLeaf("drain stamp-refuse", map[string]FlagSpec{
		"--bead": literal1, "--repo": literal1, "--actor": literal1, "--branch": literal1,
		"--docket-comment": literal1, "--dir": literal1, "--json": inert,
	})
	s.Provenance = "pb drain stamp-refuse --help (pb built from packages/pb, cmd/pb/drain_stamp.go, 2026-12-03)"
	return s
}

// pbDrainLandStatus is `pb drain land-status` (read-only pg-git-lander status).
func pbDrainLandStatus() CommandSchema {
	s := pbLeaf("drain land-status", map[string]FlagSpec{
		"--bead": literal1, "--repo": literal1, "--branch": literal1, "--json": inert,
	})
	s.Provenance = "pb drain land-status --help (pb built from packages/pb, cmd/pb/drain_land_status.go, 2026-12-03)"
	return s
}

// pbGroup builds a pb verb group (`drain`, `gate`): only -h/--help of its own,
// the leaves below it carry the real flags.
func pbGroup(name string, subs map[string]CommandSchema) CommandSchema {
	return CommandSchema{
		Name:         name,
		Provenance:   "pb " + name + " --help (pb 0.0.0-b674b6b9, this host 2026-10-05)",
		Flags:        map[string]FlagSpec{"-h": inert, "--help": inert},
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
		Subcommands:  subs,
	}
}

// pbActor is `pb actor` (pg2-28vjm). Like drain reclaim it post-dates the
// 0.0.0-b674b6b9 host binary, so its provenance names the source build.
func pbActor() CommandSchema {
	s := pbLeaf("actor", map[string]FlagSpec{
		"--role": literal1, "--scratchpad": literal1,
	})
	s.Provenance = "pb actor --help (pb built from packages/pb at pg2-28vjm, 2026-10-26)"
	return s
}

// pbUnstick is `pb unstick` (the /unstick-beads sweep's deterministic stages),
// cited against `pb unstick --help` and each stage's --help.
func pbUnstick() CommandSchema {
	leaf := func(name string, stdin StdinSpec, extra map[string]FlagSpec) CommandSchema {
		s := pbLeaf("unstick "+name, extra)
		s.Provenance = "pb unstick " + name + " --help (pb 0.0.0-66f7a333, this host 2026-11-17)"
		s.Stdin = stdin
		return s
	}
	g := pbGroup("unstick", map[string]CommandSchema{
		"prepare": leaf("prepare", StdinNever, map[string]FlagSpec{
			"--full": inert, "--id-prefix": literal1, "--json": inert,
			"--label": literal1, "--root": literal1, "--workdir": literal1,
		}),
		"batch": leaf("batch", StdinNever, map[string]FlagSpec{
			"--ids": literal1, "--json": inert, "--name": literal1, "--workdir": literal1,
		}),
		"marker": leaf("marker", StdinAlways, map[string]FlagSpec{
			"--check": inert, "--export": literal1, "--json": inert,
			"--outcome": literal1, "--reason": literal1, "--recheck-when": literal1,
		}),
		"report": leaf("report", StdinNever, map[string]FlagSpec{
			"--json": inert, "--root": literal1, "--workdir": literal1,
		}),
		// withdraw-orphans runs the support-request helper's withdraw once per
		// orphan request recorded by prepare: beads bookkeeping, the same class
		// as the other stages. Flags from the source-built `pb unstick
		// withdraw-orphans --help` (packages/pb).
		"withdraw-orphans": leaf("withdraw-orphans", StdinNever, map[string]FlagSpec{
			"--actor": literal1, "--root": literal1, "--workdir": literal1,
		}),
	})
	g.Provenance = "pb unstick --help (pb 0.0.0-66f7a333, this host 2026-11-17)"
	return g
}

// pbConvertStops is `pb convert-stops` (the one-time /pb:convert-stops
// conversion's deterministic stages): prepare exports the tracker's beads and
// writes batch files into --workdir, report prints the assembled results. Both
// write only scratch files under --workdir (an inert literal, as for unstick).
func pbConvertStops() CommandSchema {
	leaf := func(name string, extra map[string]FlagSpec) CommandSchema {
		s := pbLeaf("convert-stops "+name, extra)
		s.Provenance = "pb convert-stops " + name + " --help (pb built from packages/pb, cmd/pb/convert_stops.go, 2026-12-17)"
		return s
	}
	g := pbGroup("convert-stops", map[string]CommandSchema{
		"prepare": leaf("prepare", map[string]FlagSpec{
			"--batch-size": literal1, "--dir": literal1, "--workdir": literal1,
		}),
		"report": leaf("report", map[string]FlagSpec{"--workdir": literal1}),
	})
	g.Provenance = "pb convert-stops --help (pb built from packages/pb, cmd/pb/convert_stops.go, 2026-12-17)"
	return g
}

var pbSchema = CommandSchema{
	Name:         "pb",
	Provenance:   "pb --help (pb 0.0.0-b674b6b9, this host 2026-10-05)",
	Flags:        map[string]FlagSpec{"-h": inert, "--help": inert, "-v": inert, "--version": inert},
	UnknownFlag:  UnknownFlagInsufficient,
	EndOfOptions: true,
	Subcommands: map[string]CommandSchema{
		"actor":         pbActor(),
		"unstick":       pbUnstick(),
		"convert-stops": pbConvertStops(),
		"claims": pbGroup("claims", map[string]CommandSchema{
			// reclaim-dormant releases the claims of dormant -drain/-unblock sessions;
			// flags from the source-built `pb claims reclaim-dormant --help` (packages/pb).
			"reclaim-dormant": pbLeaf("claims reclaim-dormant", map[string]FlagSpec{
				"--actor": literal1, "--dir": literal1, "--sessions-dir": literal1,
				"--projects-dir": literal1, "--threshold": literal1,
				"--dry-run": inert, "--json": inert,
			}),
		}),
		"drain": pbGroup("drain", map[string]CommandSchema{
			"isolate": pbLeaf("drain isolate", map[string]FlagSpec{
				"--bead": literal1, "--repo": literal1, "--json": inert,
				"--actor": literal1, "--isolation": literal1,
				"--session": literal1, "--git-timeout": literal1,
			}),
			// pg2-qeod7: the drain-stuck / drain-one skills instruct `pb drain
			// reclaim` (pg2-v3hsj). It post-dates the pb binary the other leaves
			// were verified against, so its flags come from the source-built
			// `pb drain reclaim --help` (packages/pb).
			"reclaim":       pbDrainReclaim(),
			"claim-next":    pbDrainClaimNext(),
			"start":         pbDrainStart(),
			"show":          pbDrainShow(),
			"renew":         pbDrainRenew(),
			"container-hit": pbDrainContainerHit(),
			"verify-landed": pbDrainVerifyLanded(),
			"brief":         pbDrainBrief(),
			"stamp-check":   pbDrainStampCheck(),
			"stamp-refuse":  pbDrainStampRefuse(),
			"land-status":   pbDrainLandStatus(),
			"release": pbLeaf("drain release", map[string]FlagSpec{
				"--bead": literal1, "--repo": literal1,
				"--landed": literal1, "--json": inert,
			}),
		}),
		"gate": pbGroup("gate", map[string]CommandSchema{
			"create": pbLeaf("gate create", map[string]FlagSpec{
				"--blocks": literal1, "--repo": literal1,
				"--commit": literal1, "--commits": literal1,
				"--reason": literal1, "--json": inert,
			}),
			"check": pbLeaf("gate check", map[string]FlagSpec{
				"--dry-run": inert, "--json": inert,
			}),
			"attach-verified-child": pbLeaf("gate attach-verified-child", map[string]FlagSpec{
				"--impl": literal1, "--title": literal1, "--gate": literal1,
				"--actor": literal1, "--reason": literal1, "--json": inert,
				"--body-file": literal1, "--acceptance": literal1,
			}),
		}),
	},
}

// pbToolSchemas lists the schemas this file contributes to DefaultRegistry.
func pbToolSchemas() []CommandSchema {
	return []CommandSchema{pbSchema}
}
