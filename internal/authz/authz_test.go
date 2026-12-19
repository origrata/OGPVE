package authz

import "testing"

func TestACLPathMatchingAndEffectiveHas(t *testing.T) {
	cases := []struct {
		grant, object string
		want          bool
	}{
		{"/", "/vms/100", true},
		{"/vms", "/vms/100", true},
		{"/vms/100", "/vms/100", true},
		{"/vms/100", "/vms/101", false},
		{"/vms/10", "/vms/100", false}, // prefix teks bukan prefix path
		{"/storage/2", "/vms/100", false},
	}
	for _, c := range cases {
		if got := PathMatches(c.grant, c.object); got != c.want {
			t.Fatalf("PathMatches(%q,%q)=%v harap %v", c.grant, c.object, got, c.want)
		}
	}
	grants := []Grant{{Path: "/vms/100", Role: RoleOperator}}
	if !EffectiveHas(RoleViewer, grants, PrivVMPowerMgmt, "/vms/100") {
		t.Fatal("grant operator di /vms/100 harus mengizinkan PowerMgmt di sana")
	}
	if EffectiveHas(RoleViewer, grants, PrivVMPowerMgmt, "/vms/101") {
		t.Fatal("grant /vms/100 tidak boleh berlaku di /vms/101")
	}
	if EffectiveHas(RoleViewer, grants, PrivVMDelete, "/vms/100") {
		t.Fatal("operator tidak punya VM.Delete — grant operator pun tidak")
	}
	for _, p := range []string{"/", "/vms", "/vms/100", "/storage/2"} {
		if !ValidACLPath(p) {
			t.Fatalf("path valid ditolak: %q", p)
		}
	}
	for _, p := range []string{"", "vms", "/vms/", "/vms//100", "/vms/100 ", "/vms/*"} {
		if ValidACLPath(p) {
			t.Fatalf("path invalid diterima: %q", p)
		}
	}
}

func TestRoles(t *testing.T) {
	if !Has(RoleAdministrator, PrivUserModify) || !Has(RoleAdministrator, PrivVMDelete) {
		t.Fatal("administrator harus wildcard")
	}
	if !Has(RoleViewer, PrivVMAudit) || !Has(RoleViewer, PrivSysAudit) {
		t.Fatal("viewer harus bisa membaca")
	}
	if Has(RoleViewer, PrivVMPowerMgmt) || Has(RoleViewer, PrivVMAllocate) {
		t.Fatal("viewer tidak boleh mutasi")
	}
	if !Has(RoleOperator, PrivVMPowerMgmt) || !Has(RoleOperator, PrivVMAllocate) || !Has(RoleOperator, PrivVMConsole) {
		t.Fatal("operator harus bisa operasi VM")
	}
	if Has(RoleOperator, PrivVMDelete) || Has(RoleOperator, PrivUserModify) {
		t.Fatal("operator tidak boleh delete VM / kelola user")
	}
	if !Has(RoleAdministrator, PrivVMConfigDiskResize) {
		t.Fatal("administrator harus bisa resize disk")
	}
	if Has(RoleOperator, PrivVMConfigDiskResize) || Has(RoleViewer, PrivVMConfigDiskResize) {
		t.Fatal("operator/viewer tidak boleh resize disk (khusus administrator)")
	}
	if Has("role-hantu", PrivVMAudit) {
		t.Fatal("role tak dikenal tidak boleh punya privilege apa pun")
	}
	if !ValidRole(RoleViewer) || ValidRole("superuser") {
		t.Fatal("ValidRole salah")
	}
}
