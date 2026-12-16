package hypervisor

import "testing"

func TestChooseNetMode(t *testing.T) {
	cases := []struct {
		nics                         int
		bridgeExists, helper, canTap bool
		want                         string
	}{
		{0, false, false, false, "none"},
		{1, true, true, true, "tap"},
		{1, true, true, false, "bridge"},
		{1, true, false, false, "user"},
		{1, false, true, true, "user"},
		{2, false, false, false, "user"},
	}
	for i, c := range cases {
		if got := ChooseNetMode(c.nics, c.bridgeExists, c.helper, c.canTap); got != c.want {
			t.Fatalf("kasus %d: got %s want %s", i, got, c.want)
		}
	}
}

func TestVNCPortFor(t *testing.T) {
	if VNCPortFor(100) != 6000 || VNCPortFor(115) != 6015 {
		t.Fatalf("port VNC salah: %d %d", VNCPortFor(100), VNCPortFor(115))
	}
}
