package config

import (
	"strings"
	"testing"
	"time"
)

func TestConfig(t *testing.T) {
	c := Default()
	if err := c.Read(strings.NewReader(Example)); err != nil || c.Interval != 500*time.Millisecond {
		t.Fatal(err)
	}
	for _, bad := range []string{"window=\"16m\"", "interval=\"1ms\"", "color = 1", "if = \"test\"", "color=true\ncolor=false", "interface=\"x\\nfoo\""} {
		opt := Default()
		if opt.Read(strings.NewReader(bad)) == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}
