package source

import (
	"strings"
	"testing"
)

func TestProcessDeltas(t *testing.T) {
	one, err := processCSV(strings.NewReader("time,,bytes_in,bytes_out,\n12:00,App.5,600,800,\n12:00,Foo.2,10,110,\n12:00,Old.9,100,2,\n12:00,Reset.8,8,8,\n"))
	if err != nil {
		t.Fatal(err)
	}
	two, err := processCSV(strings.NewReader("time,,bytes_out,bytes_in,\n12:01,App.5,810,620,\n12:01,Foo.2,111,210,\n12:01,New.3,300,2,\n12:01,Reset.8,6,405,\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := appDeltas(one, two)
	if len(got) != 2 || got[0].Name != "Foo.2" || got[0].RX != 200 || got[1].TX != 10 {
		t.Fatal(got)
	}
}
func TestProcessLabelsAndMissingFields(t *testing.T) {
	if strings.ContainsAny(processLabel("\x1b]bad\x07"), "\x1b\x07") {
		t.Fatal("terminal control string")
	}
	for _, s := range []string{"nettop: unavailable", "time,,bytes_in,bytes_out,\n10:00,App.5,,42,\n", "time,,bytes_in,bytes_out,\n10:00,A,1,2\n10:00,A,4,5\n"} {
		if _, err := processCSV(strings.NewReader(s)); err == nil {
			t.Fatal("malformed CSV accepted")
		}
	}
}
