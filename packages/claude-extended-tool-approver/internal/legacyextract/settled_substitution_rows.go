package legacyextract

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"

// substitutionSuperseded dispositions the legacy rows whose command carries a
// command substitution, process substitution or arithmetic expansion in an
// assignment or argument. Every legacy row rejected, through the legacy-only
// substitution floor the effect engine replaces. The value is never computed
// but the inner command is judged like any other node and the worst child
// wins, so a row's verdict is its inner command's standalone verdict. The rows
// that keep reject (rm -rf / and the GIT_CONFIG fsmonitor injection) have no
// entry here.
var (
	hiddenInner    = substitutionRow{goldencorpus.NotApprove, "Legacy verdict reject is superseded: the legacy-only substitution floor (ADR 0048, \"exhaustion never cleared\") is replaced by the effect engine; operator ruling (Phillip, 2026-11-26): \"command substitution is never evaluated.\", so the inner command is judged but its value is never computed; docket rule R5 (2026-09-25): abstain when unsure but not known unsafe; P3: a program with no spec or an unresolvable inner program abstains; operator ruling on the substitution floor (2026-09-08): abstain is accepted for rows denied only through that floor. The inner program is hidden or unknowable, so the row grades not-approve and must never approve."}
	visibleUnknown = substitutionRow{goldencorpus.NotApprove, "Legacy verdict reject is superseded: operator ruling (Phillip, 2026-11-26): \"command substitution is never evaluated.\" with operator ruling (2026-09-07): \"bash -c should recurse and return worst. ie any rejection rejects.\", so the row's verdict is its inner command's standalone verdict; that verdict is abstain (the legacy chain's own standalone verdict for rm -rf of /etc is NoOpinion, and ADR 0068 reads a facet no spec opines on as Unknown), and the legacy reject came from the substitution floor the engine replaces (operator ruling 2026-09-08 accepted abstain for floor-only denials). The row grades not-approve and must never approve."}
	envNameUnknown = substitutionRow{goldencorpus.NotApprove, "Legacy verdict reject is superseded: the inner bd create is an approved tracker write, but T4 is an unknown env name and design P3 says an unknown env name abstains; the substitution floor the engine replaces no longer rejects it (operator ruling 2026-09-08). The row grades not-approve and must never approve."}
	readsOnly      = substitutionRow{goldencorpus.Approve, "Legacy verdict reject is superseded: operator ruling (Phillip, 2026-11-26): \"command substitution is never evaluated.\" and ruling (2026-09-07): \"bash -c should recurse and return worst.\", so the row's verdict is its inner commands' verdict; ADR 0075 P1: approve iff every effect of every node is positively permitted, and every inner command here is a read. The legacy reject came from the substitution floor the engine replaces. The row grades approve."}
)

var substitutionSuperseded = map[string]substitutionRow{
	"legacy_abstaining_body_still_reaches_the_fallback":                                                      hiddenInner,
	"legacy_a_capture_whose_only_refusal_is_an_unrelated_category_still_denies":                              visibleUnknown,
	"legacy_a_different_reader_piped_to_head_is_the_general_declined_pipeline_case_and_stays_rejected":       hiddenInner,
	"legacy_a_dynamic_non_literal_pgrep_pattern_stays_rejected":                                              hiddenInner,
	"legacy_arithmetic_in_target":                                                                            hiddenInner,
	"legacy_asking_body_also_falls_to_the_fallback":                                                          hiddenInner,
	"legacy_a_three_stage_pipeline_stays_rejected":                                                           readsOnly,
	"legacy_a_wrong_head_count_stays_rejected_single_pid_source_only":                                        readsOnly,
	"legacy_compound_benign_name_evil_value":                                                                 hiddenInner,
	"legacy_export_bd_create_compound":                                                                       envNameUnknown,
	"legacy_export_value_nested_sub":                                                                         hiddenInner,
	"legacy_git_ls_files_in_a_substitution_still_denies":                                                     readsOnly,
	"legacy_git_show_head_at_argument_position_stays_floored_refused_not_cleared":                            readsOnly,
	"legacy_inherit_reject":                                                                                  hiddenInner,
	"legacy_inner_ask_also_falls_to_the_default_fallback":                                                    hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row0":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row10":          hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row1":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row2":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row3":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row4":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row5":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row6":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row7":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row8":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ArithmeticMaskedEnvValue_row9":           hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row0":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row10": hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row1":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row2":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row3":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row4":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row5":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row6":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row7":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row8":  hiddenInner,
	"legacy_internal_engine_engine_integration_test_TestIntegration_ProcessSubstitutionMaskedEnvValue_row9":  hiddenInner,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_ENV_DecisiveAsk_row5":                            hiddenInner,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_UnknownExpression_Ask_row0":                      hiddenInner,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_UnknownExpression_Ask_row2":                      hiddenInner,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_UnknownExpression_Ask_row3":                      hiddenInner,
	"legacy_leading_value_curl_pipe_sh":                                                                      hiddenInner,
	"legacy_mixing_a_dynamic_path_read_with_a_known_bad_literal_path_across_substitutions_still_denies":      visibleUnknown,
	"legacy_mixing_a_dynamic_path_read_with_a_mutating_command_within_one_substitution_body_still_denies":    visibleUnknown,
	"legacy_mktemp_nested_denies_exhaustion_floor":                                                           hiddenInner,
	"legacy_near_miss_a_file_operand_on_the_checksum_tool_is_a_content_read_not_this_shape_still_escalates":  hiddenInner,
	"legacy_nix_run_denies_exhaustion_floor":                                                                 hiddenInner,
	"legacy_quoted_heredoc_into_a_non_allowlisted_reader_still_floors_as_an_argument":                        readsOnly,
	"legacy_refusal_half_a_pipeline_is_not_one_auditable_command":                                            hiddenInner,
	"legacy_refusal_half_safe_commands_declined_the_write":                                                   visibleUnknown,
	"legacy_rejecting_body_inherits_reject":                                                                  hiddenInner,
}

type substitutionRow struct {
	verdict goldencorpus.Verdict
	note    string
}

// applySubstitutionSuperseded re-grades the rows of substitutionSuperseded.
func applySubstitutionSuperseded(rows []goldencorpus.Row) {
	for i := range rows {
		if s, ok := substitutionSuperseded[rows[i].Case]; ok {
			rows[i].ExpectedVerdict = s.verdict
			rows[i].Notes += " " + s.note
		}
	}
}
