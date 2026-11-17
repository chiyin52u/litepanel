package databases

import "testing"

func TestEditRequestValidate(t *testing.T) {
	mysql, _ := Find("mysql")
	redis, _ := Find("redis")

	ok := EditRequest{Version: "8.0", Port: 3307, PublishMode: PublishAll, Restart: "unless-stopped"}
	if err := ok.Validate(mysql); err != nil {
		t.Fatal(err)
	}

	off := EditRequest{PublishMode: PublishOff, Restart: "always"}
	if err := off.Validate(mysql); err != nil {
		t.Fatal(err)
	}

	if err := (EditRequest{Port: 8080, PublishMode: PublishAll, Restart: "no"}).Validate(mysql); err == nil {
		t.Fatal("panel port accepted")
	}
	if err := (EditRequest{Port: 3307, PublishMode: "wan", Restart: "no"}).Validate(mysql); err == nil {
		t.Fatal("bad publish mode")
	}
	if err := (EditRequest{Port: 3307, PublishMode: PublishLocal, Restart: "maybe"}).Validate(mysql); err == nil {
		t.Fatal("bad restart")
	}
	if err := (EditRequest{Port: 3307, PublishMode: PublishAll, Restart: "no", Charset: "latin1"}).Validate(mysql); err == nil {
		t.Fatal("bad charset")
	}
	if err := (EditRequest{Port: 6379, PublishMode: PublishAll, Restart: "no", Maxmemory: "256mb", MaxmemoryPolicy: "allkeys-lru"}).Validate(redis); err != nil {
		t.Fatal(err)
	}
	if err := (EditRequest{Port: 6379, PublishMode: PublishAll, Restart: "no", Maxmemory: "256"}).Validate(redis); err == nil {
		t.Fatal("bad maxmemory")
	}
	if !validRedisSize("256mb") || validRedisSize("256") || validRedisSize("0mb") {
		t.Fatal("validRedisSize")
	}
	if CollationFor("utf8") != "utf8_general_ci" || DefaultCharset("") != "utf8mb4" {
		t.Fatal("charset helpers")
	}
}
