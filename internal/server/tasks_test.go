package server

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestTaskProgressAndBusy(t *testing.T) {
	h := newTaskHub()
	snapshot, ch, cancel := h.Subscribe()
	defer cancel()
	if len(snapshot) != 0 {
		t.Fatalf("snapshot %d", len(snapshot))
	}
	started := make(chan struct{})
	release := make(chan struct{})
	view, err := h.Start("cert:a", "申请证书 a.example", "gateway", func(report func(string)) error {
		report("正在申请")
		close(started)
		<-release
		return errors.New("申请失败")
	})
	if err != nil || view.Status != "running" || view.Title != "申请证书 a.example" {
		t.Fatalf("%+v %v", view, err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("task did not start")
	}
	if _, err := h.Start("cert:a", "重复", "gateway", func(report func(string)) error { return nil }); err == nil || err.Error() != "任务已存在" {
		t.Fatalf("busy err %v", err)
	}
	close(release)
	deadline := time.After(2 * time.Second)
	var sawDetail, sawError bool
	for !sawError {
		select {
		case raw := <-ch:
			var got taskView
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.Detail == "正在申请" {
				sawDetail = true
			}
			if got.Status == "error" && got.Error == "申请失败" {
				sawError = true
			}
		case <-deadline:
			t.Fatalf("timeout detail=%v", sawDetail)
		}
	}
	if !sawDetail {
		t.Fatal("missing progress")
	}
	if err := h.Run("cert:a", "续期证书 a.example", "gateway", func(report func(string)) error {
		report("正在续期")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	list := h.List()
	if len(list) != 2 || list[0].Status != "ok" || list[0].Detail != "正在续期" {
		t.Fatalf("%+v", list)
	}
}
