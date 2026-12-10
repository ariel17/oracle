package sysclock

import (
	"testing"
	"time"
)

func TestClock(t *testing.T) {
	c := Clock{}
	before := time.Now()
	if c.Now().Before(before) {
		t.Error("Now went backwards")
	}
	select {
	case <-c.After(time.Millisecond):
	case <-time.After(time.Second):
		t.Fatal("After never fired")
	}
}
