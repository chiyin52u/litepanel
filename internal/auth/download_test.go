package auth

import "testing"

func TestDownloadTicketCannotLogin(t *testing.T) {
	m := &Manager{secret: []byte("0123456789abcdef")}
	ticket, err := m.SignDownload(`/tmp/demo.bin`)
	if err != nil {
		t.Fatal(err)
	}
	path, err := m.ParseDownload(ticket)
	if err != nil || path != `/tmp/demo.bin` {
		t.Fatalf("path %q err %v", path, err)
	}
	if _, err := m.Parse(ticket); err == nil {
		t.Fatal("download ticket was accepted as a login")
	}
	login, err := m.Sign("admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ParseDownload(login); err == nil {
		t.Fatal("login token was accepted as a download ticket")
	}
}
