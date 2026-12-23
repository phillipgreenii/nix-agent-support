package cmddesc

import "testing"

func TestGetentReadDatabase(t *testing.T) {
	ok := []string{"passwd", "group", "initgroups", "hosts", "ahosts", "ahostsv4", "ahostsv6", "networks", "protocols", "rpc", "services"}
	bad := []string{"", "shadow", "gshadow", "aliases", "ethers", "netgroup", "PASSWD", "passwd ", "-s", "$DB", "sudoers"}
	for _, d := range ok {
		if !getentReadDatabase(d) {
			t.Errorf("%q must be accepted", d)
		}
	}
	for _, d := range bad {
		if getentReadDatabase(d) {
			t.Errorf("%q must be refused", d)
		}
	}
}
