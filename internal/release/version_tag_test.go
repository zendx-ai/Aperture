package release

import "testing"

func TestVersionTagMustIdentifyTheProductSeries(t *testing.T) {
	for tag, want := range map[string]bool{
		"v1": true, "v1.12": true, "v1.12.3-rc.1": true, "1.12.3-rc.1": true,
		"v1.1": false, "v1.12.3": false, "v1.12.3-rc": false,
		"v2": false, "v.1": false, "v": false, "": false, "v1.12.4": false,
	} {
		if got := matchesVersionTag(tag, "1.12.3-rc.1"); got != want {
			t.Errorf("matchesVersionTag(%q) = %t, want %t", tag, got, want)
		}
	}
}
