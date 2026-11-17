package server

import "testing"

func TestContainerOrigin(t *testing.T) {
	if containerOrigin("openresty", "openresty/openresty:1.31", nil) != "gateway" {
		t.Fatal("gateway")
	}
	if containerOrigin("mysql", "mysql:5.7", nil) != "database" {
		t.Fatal("database")
	}
	if containerOrigin("web-ui", "registry.cn-hangzhou.aliyuncs.com/cy-web/xhxcd-ui:latest", nil) != "" {
		t.Fatal("app container")
	}
	if originDenied("database", "delete") == "" || originDenied("gateway", "edit") == "" || originDenied("", "edit") != "" {
		t.Fatal("messages")
	}
	if originDenied("database", "update") == "" || originDenied("gateway", "update") == "" {
		t.Fatal("update denied")
	}
}
