package hypervisor

import "testing"

func TestChooseNetMode(t *testing.T) {
	cases := []struct {
		nics                 int
		bridgeExists, helper bool
		want                 string
	}{
		{0, false, false, "none"},
		{1, true, true, "bridge"},
		{1, true, false, "user"}, // bridge ada, helper tidak ada -> fallback dev
		{1, false, true, "user"}, // helper ada, bridge tidak ada -> fallback dev
		{2, false, false, "user"},
	}
	for i, c := range cases {
		if got := ChooseNetMode(c.nics, c.bridgeExists, c.helper); got != c.want {
			t.Fatalf("kasus %d: got %s want %s", i, got, c.want)
		}
	}
}

func TestVNCPortFor(t *testing.T) {
	if VNCPortFor(100) != 6000 || VNCPortFor(115) != 6015 {
		t.Fatalf("port VNC salah: %d %d", VNCPortFor(100), VNCPortFor(115))
	}
}
