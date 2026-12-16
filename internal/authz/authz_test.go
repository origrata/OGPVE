package authz

import "testing"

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
	if Has("role-hantu", PrivVMAudit) {
		t.Fatal("role tak dikenal tidak boleh punya privilege apa pun")
	}
	if !ValidRole(RoleViewer) || ValidRole("superuser") {
		t.Fatal("ValidRole salah")
	}
}
