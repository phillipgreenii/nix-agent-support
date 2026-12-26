package cmddesc

import "testing"

func TestSSACLIReadTokens(t *testing.T) {
	for _, tok := range []string{"ctrl", "all", "slot=0", "serialnumber=P21DA2322S", "ch=lab3", "ch=lab 3", "ld", "pd", "1:5", "CN0:2:3", "1:1-1:4", "A", "5", "show", "config", "detail", "status", "ssdinfo", "summary", "erasepattern=crypto", "outofband", "manufacturingdata", "debugtoken"} {
		if !ssacliReadToken(tok) {
			t.Errorf("ssacliReadToken(%q) = false, want true", tok)
		}
	}
	for _, tok := range []string{"", "add", "create", "delete", "modify", "remove", "rescan", "diag", "flash", "heal", "reset", "set", "clear", "target", "file=/tmp/x", "slot=", "slot=0;rm", "ch=a;b", "ch=", "erasepattern=bogus", "setpasswd", "sedtakeownership", "-x", "1:2:3:4"} {
		if ssacliReadToken(tok) {
			t.Errorf("ssacliReadToken(%q) = true, want false", tok)
		}
	}
	if ssacliShowTail("all") || ssacliShowTail("ld") {
		t.Error("a selector token must not end a read command")
	}
}
