package main

import "testing"

func TestStateAndStatusStrings(t *testing.T) {
	if got := ConnectionStateClosed.String(); got != "Closed" {
		t.Fatalf("ConnectionStateClosed.String() = %q, want Closed", got)
	}
	if got := ConnectionStateOpened.String(); got != "Opened" {
		t.Fatalf("ConnectionStateOpened.String() = %q, want Opened", got)
	}
	if got := OpenStatusSuccess.String(); got != "Success" {
		t.Fatalf("OpenStatusSuccess.String() = %q, want Success", got)
	}
	if got := OpenStatusRequestTimedOut.String(); got != "RequestTimedOut" {
		t.Fatalf("OpenStatusRequestTimedOut.String() = %q, want RequestTimedOut", got)
	}
	if got := OpenStatusDeniedBySystem.String(); got != "DeniedBySystem" {
		t.Fatalf("OpenStatusDeniedBySystem.String() = %q, want DeniedBySystem", got)
	}
}

func TestFormatHRESULT(t *testing.T) {
	if got := formatHRESULT(0); got != "0x00000000" {
		t.Fatalf("formatHRESULT(0) = %q, want 0x00000000", got)
	}
	// 0x80040154 (REGDB_E_CLASSNOTREG)
	var hr int32 = -2147221164
	if got := formatHRESULT(hr); got != "0x80040154" {
		t.Fatalf("formatHRESULT(-2147221164) = %q, want 0x80040154", got)
	}
}
