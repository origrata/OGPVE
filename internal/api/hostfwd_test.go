package api

import (
	"net/http"
	"testing"
)

// TestCreateVMHostFwdValidation mengunci validasi hostfwd di boundary API:
// format/port salah harus 400 saat create (bukan gagal belakangan saat start),
// dan hostfwd valid diterima.
func TestCreateVMHostFwdValidation(t *testing.T) {
	h := testServer(t, "http://127.0.0.1:9")
	cookie := loginCookie(t, h, "admin", "benar")

	cases := []struct {
		name string
		fwd  string
		want int
	}{
		{"format-salah", "bukan-port", http.StatusBadRequest},
		{"port-di-luar-rentang", "99999:22", http.StatusBadRequest},
		{"tanpa-port-guest", "2222", http.StatusBadRequest},
		{"valid-satu", "2222:22", http.StatusCreated},
		{"valid-banyak", "2222:22,8006:80", http.StatusCreated},
		{"kosong", "", http.StatusCreated},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := `{"name":"vm-` + c.name + `","cores":1,"memory_mb":512,"nics":[{"bridge":"vmbr0","hostfwd":"` + c.fwd + `"}]}`
			rec := doJSON(t, h, cookie, http.MethodPost, "/api/v1/vms", body)
			if rec.Code != c.want {
				t.Fatalf("hostfwd %q -> %d, harap %d: %s", c.fwd, rec.Code, c.want, rec.Body.String())
			}
		})
	}
}
