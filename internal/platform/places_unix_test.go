//go:build unix

package platform

import "testing"

// TZ names the zone when Go knows it; a TZ of another form is passed over.
func TestTimeZoneFromTZ(t *testing.T) {
	t.Setenv("TZ", "America/New_York")
	if got := TimeZone(); got != "America/New_York" {
		t.Errorf("with TZ, the zone is %q", got)
	}
	t.Setenv("TZ", "JST-9")
	if got := TimeZone(); got == "JST-9" {
		t.Errorf("a TZ that names no zone was taken: %q", got)
	}
}
