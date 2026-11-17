package dockerx

import (
	"errors"
	"testing"
)

func TestIsBenignLogErr(t *testing.T) {
	if !isBenignLogErr(errors.New("Error grabbing logs: unexpected EOF")) {
		t.Fatal("eof")
	}
	if !isBenignLogErr(errors.New("file already closed")) {
		t.Fatal("closed")
	}
	if !isBenignLogErr(errors.New("context deadline exceeded")) {
		t.Fatal("deadline")
	}
	if isBenignLogErr(errors.New("container is not running")) {
		t.Fatal("should not treat as benign")
	}
	if isBenignLogErr(nil) {
		t.Fatal("nil")
	}
}
