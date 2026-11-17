package backup

import (
	"errors"
	"testing"
)

func TestComposeNameConflict(t *testing.T) {
	if !composeNameConflict(errors.New(`Error response from daemon: Conflict. The container name "/web-api" is already in use`)) {
		t.Fatal("expected conflict")
	}
	if composeNameConflict(errors.New("Compose xhx 启动失败: no such image")) {
		t.Fatal("image error should not be treated as name conflict")
	}
}
