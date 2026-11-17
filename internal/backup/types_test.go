package backup

import "testing"

func TestFixFlattenedNginx(t *testing.T) {
	cmd, command := fixFlattenedNginx([]string{"nginx", "-g", "daemon", "off"}, "")
	if cmd != nil || command != "" {
		t.Fatalf("got %#v %q", cmd, command)
	}
	cmd, command = fixFlattenedNginx(nil, "nginx -g daemon off;")
	if cmd != nil || command != "" {
		t.Fatalf("got %#v %q", cmd, command)
	}
	cmd, command = fixFlattenedNginx([]string{"nginx", "-g", "daemon off;"}, "")
	if len(cmd) != 3 || command != "" {
		t.Fatalf("keep good argv %#v %q", cmd, command)
	}
}
