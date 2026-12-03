package platform

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

// The zone set in Windows comes back by the name the records keep.
func TestWindowsTimeZone(t *testing.T) {
	name := TimeZone()
	if name == "" {
		t.Fatal("the time zone of Windows was not read")
	}
	if _, err := time.LoadLocation(name); err != nil {
		t.Errorf("%q is not a zone Go knows: %v", name, err)
	}
	t.Logf("the time zone is %s", name)
}

func TestWindowsCommandAdvice(t *testing.T) {
	if got := CommandAdvice(`C:\Users\tanaka\.lacia\bin`); !strings.Contains(got, `;C:\Users\tanaka\.lacia\bin', 'User'`) {
		t.Errorf("the advice is %q", got)
	}
}
