package cmd

import "testing"

func TestSafeCell(t *testing.T) {
	if safeCell("  =HYPERLINK(1)") != "'  =HYPERLINK(1)" || safeCell("Rewe") != "Rewe" {
		t.Fatal("formula not neutralised")
	}
}
