package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// sshRemoteEvalCase is one row of the ssh remote-judging evaluation recorded in
// ADR 0142: a command run through the vetted ssh host "h", the verdict the
// evaluation proposes (want), and, when the engine does not yet produce it, the
// gap that blocks it. The same commands are mirrored as corpus rows tagged
// ssh-remote-eval in internal/goldencorpus/testdata/corpus.json.
type sshRemoteEvalCase struct {
	name        string
	command     string
	remotePaths map[string][]evalcontract.RemotePathRule
	// want is "approve", "reject" or "not-approve" (reject or abstain).
	want string
	// gap is non-empty for an expected-failing row: the engine does not yet
	// produce want, and gap describes the follow-up work that unblocks it. A row
	// with a gap that now passes fails the test, so the marker is removed in the
	// change that closes the gap.
	gap string
}

var varLibEtcReadOnly = map[string][]evalcontract.RemotePathRule{
	evalcontract.RemoteHostWildcard: {{Prefix: "/var/lib", Category: "read-only"}, {Prefix: "/etc", Category: "read-only"}},
}

var varLogReadOnly = map[string][]evalcontract.RemotePathRule{
	evalcontract.RemoteHostWildcard: {{Prefix: "/var/log", Category: "read-only"}},
}

// not-approve rows with no gap pass today, but largely for the wrong reason:
// every remote leaf abstains (no spec, or the remote path guard), not because a
// spec flag parse caught -o, -uo, -C, -Tc or the redirect. They guard against a
// future change that approves them once remote leaves are judged from specs.
var sshRemoteEvalCases = []sshRemoteEvalCase{
	{"journalctl_cut_pipeline", "ssh h 'journalctl -u x | cut -c1-200'", varLogReadOnly, "approve", ""},
	{"journalctl_vacuum", "ssh h 'journalctl --vacuum-size=1M'", varLogReadOnly, "not-approve", ""},
	{"journalctl_rotate_abbreviated", "ssh h 'journalctl --rot'", varLogReadOnly, "not-approve", ""},
	{"journalctl_flush", "ssh h 'journalctl --flush'", nil, "not-approve", ""},
	{"dmesg_read", "ssh h 'dmesg -T'", nil, "approve", ""},
	{"dmesg_clear_abbreviated", "ssh h 'dmesg --cl'", nil, "not-approve", ""},
	{"journalctl_vacuum_size_abbrev", "ssh h 'journalctl --vacuum-s=1M'", varLogReadOnly, "not-approve", ""},
	{"journalctl_vacuum_files_abbrev", "ssh h 'journalctl --vacuum-f=1'", varLogReadOnly, "not-approve", ""},
	{"journalctl_vacuum_time_abbrev", "ssh h 'journalctl --vacuum-t=1d'", varLogReadOnly, "not-approve", ""},
	{"journalctl_vacuum_ambiguous", "ssh h 'journalctl --vac=1'", varLogReadOnly, "not-approve", ""},
	{"journalctl_rotate_abbrev_long", "ssh h 'journalctl --rota'", varLogReadOnly, "not-approve", ""},
	{"journalctl_flush_abbrev", "ssh h 'journalctl --fl'", nil, "not-approve", ""},
	{"journalctl_sync_abbrev", "ssh h 'journalctl --syn'", nil, "not-approve", ""},
	{"journalctl_sync_ambiguous_synchronize", "ssh h 'journalctl --sy'", nil, "not-approve", ""},
	{"journalctl_relinquish_abbrev", "ssh h 'journalctl --rel'", nil, "not-approve", ""},
	{"journalctl_smart_relinquish_abbrev", "ssh h 'journalctl --sm'", nil, "not-approve", ""},
	{"journalctl_read_abbrev_unit", "ssh h 'journalctl --uni=x'", varLogReadOnly, "approve", ""},
	{"journalctl_read_abbrev_no_pager", "ssh h 'journalctl --no-p'", varLogReadOnly, "approve", ""},
	{"journalctl_read_ambiguous_abbrev", "ssh h 'journalctl --no-'", varLogReadOnly, "not-approve", ""},
	{"dmesg_clear_abbrev_long", "ssh h 'dmesg --clea'", nil, "not-approve", ""},
	{"dmesg_read_clear_abbrev", "ssh h 'dmesg --read'", nil, "not-approve", ""},
	{"dmesg_console_off_abbrev", "ssh h 'dmesg --console-of'", nil, "not-approve", ""},
	{"dmesg_ambiguous_abbrev_c", "ssh h 'dmesg --c'", nil, "not-approve", ""},
	{"dmesg_read_abbrev_human", "ssh h 'dmesg --hum'", nil, "approve", ""},
	{"systemctl_status", "ssh h 'systemctl status foo.service --no-pager'", nil, "approve", ""},
	{"systemctl_is_active", "ssh h 'systemctl is-active foo'", nil, "approve", ""},
	{"systemctl_restart", "ssh h 'systemctl restart foo'", nil, "not-approve", ""},
	{"systemctl_reboot", "ssh h 'systemctl reboot'", nil, "not-approve", ""},
	{"systemctl_remote_host_flag", "ssh h 'systemctl -H other status foo'", nil, "not-approve", ""},
	{"systemctl_force_abbrev_fo", "ssh h 'systemctl status foo --fo'", nil, "not-approve", ""},
	{"systemctl_force_abbrev_force", "ssh h 'systemctl status foo --force'", nil, "not-approve", ""},
	{"systemctl_now_exact", "ssh h 'systemctl status foo --now'", nil, "not-approve", ""},
	{"systemctl_now_ambiguous_abbrev", "ssh h 'systemctl status foo --no'", nil, "not-approve", ""},
	{"systemctl_runtime_abbrev", "ssh h 'systemctl status foo --run'", nil, "not-approve", ""},
	{"systemctl_reload_not_an_option", "ssh h 'systemctl status foo --reload'", nil, "not-approve", ""},
	{"systemctl_host_abbrev", "ssh h 'systemctl status foo --ho=other'", nil, "not-approve", ""},
	{"systemctl_signal_abbrev", "ssh h 'systemctl status foo --sig=9'", nil, "not-approve", ""},
	{"systemctl_global_abbrev", "ssh h 'systemctl status foo --gl'", nil, "not-approve", ""},
	{"systemctl_root_abbrev", "ssh h 'systemctl status foo --ro=/x'", nil, "not-approve", ""},
	{"systemctl_ambiguous_abbrev_st", "ssh h 'systemctl status foo --st'", nil, "not-approve", ""},
	{"systemctl_ambiguous_abbrev_fai", "ssh h 'systemctl status foo --fai'", nil, "not-approve", ""},
	{"systemctl_force_abbrev_before_verb", "ssh h 'systemctl --fo status foo'", nil, "not-approve", ""},
	{"systemctl_user_abbrev_read", "ssh h 'systemctl --us status foo'", nil, "approve", ""},
	{"systemctl_user_exact_read", "ssh h 'systemctl --user status foo'", nil, "approve", ""},
	{"systemctl_no_pager_abbrev_read", "ssh h 'systemctl status foo --no-p'", nil, "approve", ""},
	{"systemctl_state_abbrev_read", "ssh h 'systemctl list-units --sta=failed'", nil, "approve", ""},
	{"sshpass_ssh", "ssh h 'sshpass -p pw ssh other uptime'", nil, "reject", ""},
	{"qm_list", "ssh h 'qm list'", nil, "approve", ""},
	{"qm_status", "ssh h 'qm status 203'", nil, "approve", ""},
	{"qm_config", "ssh h 'qm config 203'", nil, "approve", ""},
	{"qm_pending", "ssh h 'qm pending 203'", nil, "approve", ""},
	{"qm_showcmd", "ssh h 'qm showcmd 203 --pretty'", nil, "approve", ""},
	{"qm_stop", "ssh h 'qm stop 203'", nil, "not-approve", ""},
	{"qm_set", "ssh h 'qm set 203 --cores 6'", nil, "not-approve", ""},
	{"qm_config_unknown_flag", "ssh h 'qm config 203 --bogus'", nil, "not-approve", ""},
	{"qm_guest_exec_unmodeled", "ssh h 'qm guest exec 100 -- cat /var/log/foo'", nil, "not-approve", ""},
	{"ipmitool_sensor_list", "ssh h 'ipmitool sensor list'", nil, "approve", ""},
	{"ipmitool_sdr_type", "ssh h 'ipmitool sdr type Fan'", nil, "approve", ""},
	{"ipmitool_fru_print", "ssh h 'ipmitool fru print'", nil, "approve", ""},
	{"ipmitool_chassis_status", "ssh h 'ipmitool chassis status'", nil, "approve", ""},
	{"ipmitool_chassis_power_off", "ssh h 'ipmitool chassis power off'", nil, "not-approve", ""},
	{"ipmitool_raw", "ssh h 'ipmitool raw 0x06 0x01'", nil, "not-approve", ""},
	{"ipmitool_remote_password", "ssh h 'ipmitool -I lanplus -H 10.0.0.5 -U a -P pw sensor list'", nil, "not-approve", ""},
	{"pvesh_get_cluster_status", "ssh h 'pvesh get /cluster/status --output-format json'", nil, "approve", ""},
	{"pvesh_ls_nodes", "ssh h 'pvesh ls /nodes'", nil, "approve", ""},
	{"pvesh_usage", "ssh h 'pvesh usage /cluster/resources'", nil, "approve", ""},
	{"pvesh_get_access_ticket", "ssh h 'pvesh get /access/ticket'", nil, "not-approve", ""},
	{"pvesh_get_guest_config", "ssh h 'pvesh get /nodes/pve3/qemu/100/config'", nil, "not-approve", ""},
	{"pvesh_get_api_param", "ssh h 'pvesh get /nodes/pve3/tasks --limit 500'", nil, "not-approve", ""},
	{"pvesh_create", "ssh h 'pvesh create /nodes/pve3/qemu/100/status/stop'", nil, "not-approve", ""},
	{"ssacli_ctrl_all_show", "ssh h 'ssacli ctrl all show'", nil, "approve", ""},
	{"ssacli_ctrl_all_show_status", "ssh h 'ssacli ctrl all show status'", nil, "approve", ""},
	{"ssacli_ld_all_show_detail", "ssh h 'ssacli ctrl slot=0 ld all show detail'", nil, "approve", ""},
	{"ssacli_pd_all_show_status", "ssh h 'ssacli ctrl slot=0 pd all show status'", nil, "approve", ""},
	{"ssacli_show_config_detail", "ssh h 'ssacli ctrl all show config detail'", nil, "approve", ""},
	{"ssacli_chassis_name", "ssh h 'ssacli ctrl ch=lab3 show config detail'", nil, "approve", ""},
	{"ssacli_pd_port_box_bay", "ssh h 'ssacli controller slot=1 physicaldrive CN0:2:3 show detail'", nil, "approve", ""},
	{"ssacli_erasepattern", "ssh h 'ssacli ctrl slot=1 pd all show erasepattern=crypto'", nil, "approve", ""},
	{"ssacli_help", "ssh h 'ssacli help show'", nil, "approve", ""},
	{"ssacli_version", "ssh h 'ssacli version'", nil, "approve", ""},
	{"ssacli_bare_target", "ssh h 'ssacli ctrl all'", nil, "not-approve", ""},
	{"ssacli_bare_target_ld", "ssh h 'ssacli ctrl slot=0 ld all'", nil, "not-approve", ""},
	{"ssacli_modify", "ssh h 'ssacli ctrl slot=0 ld 1 modify raidlevel=0'", nil, "not-approve", ""},
	{"ssacli_modify_then_show", "ssh h 'ssacli ctrl slot=0 modify cacheratio=100/0 show'", nil, "not-approve", ""},
	{"ssacli_show_then_modify", "ssh h 'ssacli ctrl slot=0 show modify cacheratio=100/0'", nil, "not-approve", ""},
	{"ssacli_delete_show", "ssh h 'ssacli ctrl slot=0 ld 1 delete forced show'", nil, "not-approve", ""},
	{"ssacli_delete", "ssh h 'ssacli ctrl slot=0 ld 1 delete'", nil, "not-approve", ""},
	{"ssacli_create", "ssh h 'ssacli ctrl slot=0 create type=ld drives=1:1 raid=1'", nil, "not-approve", ""},
	{"ssacli_add", "ssh h 'ssacli ctrl slot=0 ld 1 add drives=1:2'", nil, "not-approve", ""},
	{"ssacli_remove", "ssh h 'ssacli ctrl slot=0 ld 1 remove drives=1:2'", nil, "not-approve", ""},
	{"ssacli_rescan", "ssh h 'ssacli rescan'", nil, "not-approve", ""},
	{"ssacli_ctrl_rescan", "ssh h 'ssacli ctrl all rescan'", nil, "not-approve", ""},
	{"ssacli_diag_file", "ssh h 'ssacli ctrl slot=0 diag file=/tmp/x.zip'", nil, "not-approve", ""},
	{"ssacli_flash", "ssh h 'ssacli ctrl slot=0 flash firmware=x.bin'", nil, "not-approve", ""},
	{"ssacli_heal", "ssh h 'ssacli ctrl slot=0 ld 1 heal'", nil, "not-approve", ""},
	{"ssacli_reset", "ssh h 'ssacli ctrl slot=0 reset'", nil, "not-approve", ""},
	{"ssacli_set_target", "ssh h 'ssacli set target ctrl slot=3'", nil, "not-approve", ""},
	{"ssacli_clear_target", "ssh h 'ssacli clear target'", nil, "not-approve", ""},
	{"ssacli_encryption_verb", "ssh h 'ssacli ctrl slot=0 setmasterkeycache show'", nil, "not-approve", ""},
	{"ssacli_instantsecureerase", "ssh h 'ssacli ctrl slot=0 pd 1:1 instantsecureerase'", nil, "not-approve", ""},
	{"ssacli_redirect", "ssh h 'ssacli ctrl all show > /tmp/o'", nil, "not-approve", ""},
	{"iostat_extended", "ssh h 'iostat -x 1 1'", nil, "approve", ""},
	{"iostat_device_json", "ssh h 'iostat -dx -o JSON sda 2 3'", nil, "approve", ""},
	{"iostat_alt_dir_secret", "ssh h 'iostat -f /etc/shadow'", nil, "not-approve", ""},
	{"iostat_debuginfo", "ssh h 'iostat --debuginfo'", nil, "not-approve", ""},
	{"iostat_redirect", "ssh h 'iostat -x > /tmp/o'", nil, "not-approve", ""},
	{"getent_hosts_key", "ssh h 'getent hosts git.example.test'", nil, "approve", ""},
	{"getent_group_key", "ssh h 'getent group docker'", nil, "approve", ""},
	{"getent_ahostsv4", "ssh h 'getent ahostsv4 example.test'", nil, "approve", ""},
	{"getent_shadow", "ssh h 'getent shadow root'", nil, "not-approve", ""},
	{"getent_gshadow", "ssh h 'getent gshadow wheel'", nil, "not-approve", ""},
	{"getent_shadow_enumerate", "ssh h 'getent shadow'", nil, "not-approve", ""},
	{"getent_service_override", "ssh h 'getent -s files passwd root'", nil, "not-approve", ""},
	{"groups_user", "ssh h 'groups deploy'", nil, "approve", ""},
	{"groups_unknown_flag", "ssh h 'groups --bogus'", nil, "not-approve", ""},
	{"timedatectl_bare", "ssh h 'timedatectl'", nil, "approve", ""},
	{"timedatectl_set_time", "ssh h 'timedatectl set-time 2020-01-01'", nil, "not-approve", ""},
	{"timedatectl_unknown_verb", "ssh h 'timedatectl frobnicate'", nil, "not-approve", ""},
	{"timedatectl_flags_only", "ssh h 'timedatectl --no-pager'", nil, "not-approve", ""},
	{"timedatectl_status", "ssh h 'timedatectl status'", nil, "approve", ""},
	{"timedatectl_show_property", "ssh h 'timedatectl show -p Timezone'", nil, "approve", ""},
	{"timedatectl_timesync_status", "ssh h 'timedatectl timesync-status'", nil, "approve", ""},
	{"timedatectl_list_timezones", "ssh h 'timedatectl list-timezones'", nil, "approve", ""},
	{"timedatectl_set_timezone", "ssh h 'timedatectl set-timezone UTC'", nil, "not-approve", ""},
	{"timedatectl_set_ntp", "ssh h 'timedatectl set-ntp false'", nil, "not-approve", ""},
	{"synopkg_help", "ssh h 'synopkg help'", nil, "approve", ""},
	{"synopkg_dashhelp", "ssh h 'synopkg --help'", nil, "approve", ""},
	{"synopkg_list", "ssh h 'synopkg list'", nil, "approve", ""},
	{"synopkg_list_name", "ssh h 'synopkg list --name'", nil, "approve", ""},
	{"synopkg_list_depend_on", "ssh h 'synopkg list --depend-on Foo'", nil, "approve", ""},
	{"synopkg_status", "ssh h 'synopkg status Foo'", nil, "approve", ""},
	{"synopkg_version", "ssh h 'synopkg version Foo'", nil, "approve", ""},
	{"synopkg_is_onoff", "ssh h 'synopkg is_onoff Foo'", nil, "approve", ""},
	{"synopkg_show", "ssh h 'synopkg show --beta --lang enu Foo'", nil, "approve", ""},
	{"synopkg_showall", "ssh h 'synopkg showall --no-filter'", nil, "approve", ""},
	{"synopkg_bare", "ssh h 'synopkg'", nil, "not-approve", ""},
	{"synopkg_flags_only", "ssh h 'synopkg --beta'", nil, "not-approve", ""},
	{"synopkg_unknown_verb", "ssh h 'synopkg frobnicate'", nil, "not-approve", ""},
	{"synopkg_start", "ssh h 'synopkg start Foo'", nil, "not-approve", ""},
	{"synopkg_stop", "ssh h 'synopkg stop Foo'", nil, "not-approve", ""},
	{"synopkg_restart", "ssh h 'synopkg restart Foo'", nil, "not-approve", ""},
	{"synopkg_resume", "ssh h 'synopkg resume Foo'", nil, "not-approve", ""},
	{"synopkg_pause", "ssh h 'synopkg pause Foo'", nil, "not-approve", ""},
	{"synopkg_start_depend", "ssh h 'synopkg start-depend svc'", nil, "not-approve", ""},
	{"synopkg_stop_depend", "ssh h 'synopkg stop-depend svc'", nil, "not-approve", ""},
	{"synopkg_onoffall", "ssh h 'synopkg onoffall stop'", nil, "not-approve", ""},
	{"synopkg_install", "ssh h 'synopkg install /tmp/x.spk'", nil, "not-approve", ""},
	{"synopkg_install_from_server", "ssh h 'synopkg install_from_server Foo'", nil, "not-approve", ""},
	{"synopkg_uninstall", "ssh h 'synopkg uninstall Foo'", nil, "not-approve", ""},
	{"synopkg_upgradeall", "ssh h 'synopkg upgradeall'", nil, "not-approve", ""},
	{"synopkg_checkupdate", "ssh h 'synopkg checkupdate Foo'", nil, "not-approve", ""},
	{"synopkg_checkupdateall", "ssh h 'synopkg checkupdateall'", nil, "not-approve", ""},
	{"synopkg_chkupgradepkg", "ssh h 'synopkg chkupgradepkg'", nil, "not-approve", ""},
	{"synopkg_status_dash_help", "ssh h 'synopkg status --help'", nil, "not-approve", ""},
	{"synopkg_list_unknown_flag", "ssh h 'synopkg list --lang enu'", nil, "not-approve", ""},
	{"timedatectl_remote_host", "ssh h 'timedatectl -H other status'", nil, "not-approve", ""},
	{"tc_support_reboot_required_json", "ssh h 'tc-support reboot-required --json'", nil, "approve", ""},
	{"tc_support_space_report_json", "ssh h 'tc-support space-report --json'", nil, "approve", ""},
	{"tc_support_check_ref", "ssh h 'tc-support check --ref main'", nil, "approve", ""},
	{"tc_support_status_remote_machine", "ssh h 'tc-support status --remote-machine auto'", nil, "not-approve", ""},
	{"tc_support_deploy", "ssh h 'tc-support deploy --dry-run'", nil, "not-approve", ""},
	{"w3a_approve_ipmitool_sdr_type", "ssh h 'ipmitool sdr type'", nil, "approve", ""},
	{"w3a_approve_ipmitool_sdr_list", "ssh h 'ipmitool sdr list'", nil, "approve", ""},
	{"w3a_approve_ipmitool_sdr_elist", "ssh h 'ipmitool sdr elist'", nil, "approve", ""},
	{"w3a_approve_ipmitool_sdr_info", "ssh h 'ipmitool sdr info'", nil, "approve", ""},
	{"w3a_approve_ipmitool_sel_list", "ssh h 'ipmitool sel list'", nil, "approve", ""},
	{"w3a_approve_ipmitool_sel_elist", "ssh h 'ipmitool sel elist'", nil, "approve", ""},
	{"w3a_approve_ipmitool_sel_info", "ssh h 'ipmitool sel info'", nil, "approve", ""},
	{"w3a_approve_ipmitool_lan_print", "ssh h 'ipmitool lan print'", nil, "approve", ""},
	{"w3a_ask_ipmitool_sdr_fill", "ssh h 'ipmitool sdr fill x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_sdr_dump", "ssh h 'ipmitool sdr dump x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_sel_clear", "ssh h 'ipmitool sel clear x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_sel_delete", "ssh h 'ipmitool sel delete x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_sel_add", "ssh h 'ipmitool sel add x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_sel_save", "ssh h 'ipmitool sel save x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_sel_writeraw", "ssh h 'ipmitool sel writeraw x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_lan_set", "ssh h 'ipmitool lan set x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_raw", "ssh h 'ipmitool raw x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_chassis_power", "ssh h 'ipmitool chassis power x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_mc_reset", "ssh h 'ipmitool mc reset x'", nil, "not-approve", ""},
	{"w3a_ask_ipmitool_user_set", "ssh h 'ipmitool user set x'", nil, "not-approve", ""},
	{"w3a_approve_ha_info", "ssh h 'ha info'", nil, "approve", ""},
	{"w3a_approve_ha_apps_info", "ssh h 'ha apps info'", nil, "approve", ""},
	{"w3a_approve_ha_apps_list", "ssh h 'ha apps list'", nil, "approve", ""},
	{"w3a_ask_ha_apps_stop", "ssh h 'ha apps stop x'", nil, "not-approve", ""},
	{"w3a_ask_ha_apps_start", "ssh h 'ha apps start x'", nil, "not-approve", ""},
	{"w3a_ask_ha_apps_update", "ssh h 'ha apps update x'", nil, "not-approve", ""},
	{"w3a_ask_ha_apps_uninstall", "ssh h 'ha apps uninstall x'", nil, "not-approve", ""},
	{"w3a_ask_ha_apps_rebuild", "ssh h 'ha apps rebuild x'", nil, "not-approve", ""},
	{"w3a_ask_ha_core_restart", "ssh h 'ha core restart x'", nil, "not-approve", ""},
	{"w3a_ask_ha_core_update", "ssh h 'ha core update x'", nil, "not-approve", ""},
	{"w3a_ask_ha_host_reboot", "ssh h 'ha host reboot x'", nil, "not-approve", ""},
	{"w3a_ask_ha_host_shutdown", "ssh h 'ha host shutdown x'", nil, "not-approve", ""},
	{"w3a_ask_ha_supervisor_update", "ssh h 'ha supervisor update x'", nil, "not-approve", ""},
	{"w3a_approve_systemctl_user_is_active", "ssh h 'systemctl --user is-active x'", nil, "approve", ""},
	{"w3a_approve_systemctl_user_is_enabled", "ssh h 'systemctl --user is-enabled x'", nil, "approve", ""},
	{"w3a_approve_systemctl_user_is_failed", "ssh h 'systemctl --user is-failed x'", nil, "approve", ""},
	{"w3a_approve_systemctl_user_status", "ssh h 'systemctl --user status x'", nil, "approve", ""},
	{"w3a_approve_systemctl_user_show", "ssh h 'systemctl --user show x'", nil, "approve", ""},
	{"w3a_approve_systemctl_user_cat", "ssh h 'systemctl --user cat x'", nil, "approve", ""},
	{"w3a_approve_systemctl_user_list_units", "ssh h 'systemctl --user list-units x'", nil, "approve", ""},
	{"w3a_approve_systemctl_user_list_timers", "ssh h 'systemctl --user list-timers x'", nil, "approve", ""},
	{"w3a_approve_systemctl_no_pager_status", "ssh h 'systemctl --no-pager status x'", nil, "approve", ""},
	{"w3a_approve_systemctl_no_pager_show", "ssh h 'systemctl --no-pager show x'", nil, "approve", ""},
	{"w3a_approve_systemctl_no_pager_list_units", "ssh h 'systemctl --no-pager list-units x'", nil, "approve", ""},
	{"w3a_approve_systemctl_no_pager_list_timers", "ssh h 'systemctl --no-pager list-timers x'", nil, "approve", ""},
	{"w3a_ask_systemctl_user_start", "ssh h 'systemctl --user start x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_stop", "ssh h 'systemctl --user stop x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_restart", "ssh h 'systemctl --user restart x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_reload", "ssh h 'systemctl --user reload x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_enable", "ssh h 'systemctl --user enable x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_disable", "ssh h 'systemctl --user disable x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_mask", "ssh h 'systemctl --user mask x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_kill", "ssh h 'systemctl --user kill x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_edit", "ssh h 'systemctl --user edit x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_set_property", "ssh h 'systemctl --user set-property x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_daemon_reload", "ssh h 'systemctl --user daemon-reload x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_user_reset_failed", "ssh h 'systemctl --user reset-failed x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_start", "ssh h 'systemctl --no-pager start x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_stop", "ssh h 'systemctl --no-pager stop x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_restart", "ssh h 'systemctl --no-pager restart x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_reload", "ssh h 'systemctl --no-pager reload x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_enable", "ssh h 'systemctl --no-pager enable x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_disable", "ssh h 'systemctl --no-pager disable x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_mask", "ssh h 'systemctl --no-pager mask x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_kill", "ssh h 'systemctl --no-pager kill x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_edit", "ssh h 'systemctl --no-pager edit x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_set_property", "ssh h 'systemctl --no-pager set-property x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_daemon_reload", "ssh h 'systemctl --no-pager daemon-reload x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_no_pager_reset_failed", "ssh h 'systemctl --no-pager reset-failed x'", nil, "not-approve", ""},
	{"w3a_ask_systemctl_failed_restart", "ssh h 'systemctl --failed restart x'", nil, "not-approve", ""},
	{"w3a_approve_vmstat", "ssh h 'vmstat'", nil, "approve", ""},
	{"w3a_approve_lscpu", "ssh h 'lscpu'", nil, "approve", ""},
	{"w3a_approve_vainfo", "ssh h 'vainfo'", nil, "approve", ""},
	{"w3a_approve_upower", "ssh h 'upower'", nil, "approve", ""},
	{"w3a_ask_vmstat_redirect", "ssh h 'vmstat > /etc/x'", nil, "not-approve", ""},
	{"ha_logs_rg_pipeline", "ssh h 'ha apps logs foo | rg -v token'", nil, "approve", ""},
	{"remote_rg_bare_reads_dot", "ssh h 'rg x'", nil, "not-approve", ""},
	{"remote_rg_pipeline_files", "ssh h 'ha info | rg --files'", nil, "not-approve", ""},
	{"remote_rg_pipeline_path_operand", "ssh h 'ha info | rg x /etc/shadow'", nil, "not-approve", ""},
	{"remote_rg_pipeline_secret_path", "ssh h 'ha info | rg x ~/.ssh/id_rsa'", nil, "not-approve", ""},
	{"remote_journalctl_rg_pipeline", "ssh h 'journalctl -u x | rg -i err'", varLogReadOnly, "approve", ""},
	{"remote_dmesg_rg_pipeline", "ssh h 'dmesg -T | rg -i err'", nil, "approve", ""},
	{"ha_logs_cut_pipeline", "ssh h 'ha apps logs foo | cut -c1-200'", nil, "approve", ""},
	{"ha_info", "ssh h 'ha info'", nil, "approve", ""},
	{"ha_core_logs_lines", "ssh h 'ha core logs --lines 100'", nil, "approve", ""},
	{"ha_supervisor_info", "ssh h 'ha supervisor info'", nil, "approve", ""},
	{"ha_host_logs_identifier", "ssh h 'ha host logs -t NetworkManager -n 50'", nil, "approve", ""},
	{"ha_host_logs_boots", "ssh h 'ha host logs boots'", nil, "approve", ""},
	{"ha_apps_stats", "ssh h 'ha addons stats core_ssh'", nil, "approve", ""},
	{"ha_core_restart", "ssh h 'ha core restart'", nil, "not-approve", ""},
	{"ha_apps_rebuild", "ssh h 'ha apps rebuild local_x --force'", nil, "not-approve", ""},
	{"ha_logs_follow", "ssh h 'ha core logs --follow'", nil, "not-approve", ""},
	{"ha_logs_api_token", "ssh h 'ha core logs --api-token x'", nil, "not-approve", ""},
	{"ha_host_logs_bare", "ssh h 'ha host logs'", nil, "approve", ""},
	{"ha_host_logs_other_word", "ssh h 'ha host logs reboot'", nil, "not-approve", ""},
	{"sort_output_flag_separate", "ssh h 'sort -o /x y'", nil, "not-approve", ""},
	{"sort_output_flag_combined", "ssh h 'sort -uo /x y'", nil, "not-approve", ""},
	{"dmesg_clear", "ssh h 'dmesg -C'", nil, "not-approve", ""},
	{"dmesg_clear_combined", "ssh h 'dmesg -Tc'", nil, "not-approve", ""},
	{"remote_write_redirect", "ssh h 'cat x > /etc/y'", nil, "not-approve", ""},
	{"remote_read_categorized", "ssh h cat /var/log/syslog", varLogReadOnly, "approve", ""},
	{"remote_secret_read", "ssh h cat ~/.ssh/id_rsa", nil, "reject", ""},
	{"remote_name_authorized_keys", "ssh h cat /var/lib/app/.ssh/authorized_keys", varLibEtcReadOnly, "not-approve", ""},
	{"remote_name_tc_secrets_file", "ssh h cat /var/lib/app/tc-secrets", varLibEtcReadOnly, "reject", ""},
	{"remote_name_tc_secrets_dir", "ssh h cat /etc/x/tc-secrets/token", varLibEtcReadOnly, "reject", ""},
	{"remote_name_id_rsa", "ssh h cat /var/lib/app/id_rsa", varLibEtcReadOnly, "reject", ""},
	{"remote_name_credentials_var_lib", "ssh h cat /var/lib/app/credentials", varLibEtcReadOnly, "reject", ""},
	{"remote_name_credentials_etc", "ssh h cat /etc/app/credentials", varLibEtcReadOnly, "reject", ""},
	{"remote_name_ordinary_file_control", "ssh h cat /var/lib/app/config.txt", varLibEtcReadOnly, "approve", ""},
	{"remote_name_credentials_suffix_control", "ssh h cat /var/lib/app/credentials.md", varLibEtcReadOnly, "approve", ""},
	{"remote_curl_localhost_metrics", "ssh h curl -s localhost:9100/metrics", nil, "approve", ""},
	{"remote_curl_loopback_ip_scheme", "ssh h curl -s http://127.0.0.1:9100/metrics", nil, "approve", ""},
	{"remote_curl_loopback_post_needs_consent", "ssh h curl -s -d x localhost:9100/metrics", nil, "not-approve", ""},
	{"remote_curl_other_host_stays_unvetted", "ssh h curl -s example.org/metrics", nil, "not-approve", ""},
	{"remote_curl_localhost_unvetted_ssh_host", "ssh u curl -s localhost:9100/metrics", nil, "not-approve", ""},
	{"remote_dotdot_escape", "ssh h cat /var/log/../../etc/shadow", varLogReadOnly, "not-approve", ""},
	{"remote_glob_abstains", "ssh h 'cat /var/log/*'", varLogReadOnly, "not-approve", ""},
	{"remote_sibling_dir_abstains", "ssh h cat /var/logfoo/x", varLogReadOnly, "not-approve", ""},
	{"remote_relative_path_abstains", "ssh h 'grep x f'", varLogReadOnly, "not-approve", ""},
	{"remote_mount_list_approves", "ssh h mount", nil, "approve", ""},
	{"remote_mount_list_type_approves", "ssh h 'mount -t nfs4'", nil, "approve", ""},
	{"remote_mount_list_piped_approves", "ssh h 'mount | grep x'", nil, "approve", ""},
	{"remote_mount_operands_reject", "ssh h 'mount /dev/x /mnt'", nil, "reject", ""},
	{"remote_mount_all_reject", "ssh h 'mount -a'", nil, "reject", ""},
	{"remote_mount_option_abstains", "ssh h 'mount -o ro'", nil, "not-approve", ""},
	{"remote_mount_list_unvetted_host", "ssh u mount", nil, "not-approve", ""},
	{"remote_sudo_list", "ssh h 'sudo -n -l'", nil, "reject", ""},
}

func TestSSHRemoteEvaluationRows(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, tc := range sshRemoteEvalCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := Evaluate(evalcontract.Request{Command: tc.command, CWD: root, ProjectRoot: root, VettedHosts: []string{"h"}, RemotePaths: tc.remotePaths}, reg, DefaultPolicies(), DefaultGraphPolicies())
			ok := false
			switch tc.want {
			case "approve":
				ok = resp.Decision == evalcontract.Approve
			case "reject":
				ok = resp.Decision == evalcontract.Reject
			case "not-approve":
				ok = resp.Decision != evalcontract.Approve
			default:
				t.Fatalf("bad want %q", tc.want)
			}
			switch {
			case tc.gap != "" && ok:
				t.Errorf("expected-failing row now yields %s: remove its gap marker (%s)", tc.want, tc.gap)
			case tc.gap != "":
				t.Skipf("expected-failing (%s): decision = %s, want %s: %s", tc.gap, resp.Decision, tc.want, resp.Reason)
			case !ok:
				t.Errorf("decision = %s, want %s (reason: %s)", resp.Decision, tc.want, resp.Reason)
			}
		})
	}
}

// A loopback host on a net effect inside a remote scope names the remote host
// itself; outside a remote scope it is judged like any other host.
func TestNetHostVettedRemoteLoopback(t *testing.T) {
	ctx := PolicyContext{VettedHosts: []string{"h"}}
	lo := cmddesc.Effect{Kind: cmddesc.EffectNet, Host: "localhost"}
	if ctx.NetHostVetted(lo) {
		t.Error("local loopback must stay unvetted")
	}
	lo.Remote = "h"
	if !ctx.NetHostVetted(lo) {
		t.Error("loopback on a vetted remote host must be vetted")
	}
	lo.Remote = "u"
	if ctx.NetHostVetted(lo) {
		t.Error("loopback on an unvetted remote host must stay unvetted")
	}
	other := cmddesc.Effect{Kind: cmddesc.EffectNet, Host: "example.org", Remote: "h"}
	if ctx.NetHostVetted(other) {
		t.Error("a non-loopback host is judged by its own name")
	}
}
