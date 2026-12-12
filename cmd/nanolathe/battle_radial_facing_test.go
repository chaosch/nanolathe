package main

import "testing"

// A mod's four facing buttons carry the same unit code plus a direction
// suffix, so the ring shows the factory once. Equally long codes keep the first
// one the menu lists.
func TestCollapseFacingFamiliesKeepsOnePerDirection(t *testing.T) {
	products := []string{"ARMWIN_E", "ARMWIN_W", "ARMWIN_N", "ARMWIN_S", "ARMSOLAR", "ARMMEX"}
	known := func(code string) bool { return code == "armwin" }
	got := collapseFacingFamilies(products, known)
	want := []string{"ARMWIN_E", "ARMSOLAR", "ARMMEX"}
	if len(got) != len(want) {
		t.Fatalf("products = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("products = %v, want %v", got, want)
		}
	}
}

// A mod that also ships the bare unit keeps it: it is the family's shortest
// code, so the ring offers the whole building and no arrow.
func TestCollapseFacingFamiliesKeepsTheBareName(t *testing.T) {
	products := []string{"ARMWIN_E", "ARMWIN", "ARMWIN_W"}
	known := func(code string) bool { return code == "armwin" }
	got := collapseFacingFamilies(products, known)
	if len(got) != 1 || got[0] != "ARMWIN" {
		t.Fatalf("products = %v, want the bare ARMWIN alone", got)
	}
}

// The underscore-free spelling splits only when the code without its last
// letter is itself a unit: a name that merely ends in a direction letter keeps
// its whole spelling and never pairs with a neighbour.
func TestCollapseFacingFamiliesReadsBareSuffixesOnlyForKnownUnits(t *testing.T) {
	products := []string{"ARMWINE", "ARMWINW", "ARMWIN", "ARMWIN2"}
	known := func(code string) bool { return code == "armwin" }
	got := collapseFacingFamilies(products, known)
	want := []string{"ARMWIN", "ARMWIN2"}
	if len(got) != len(want) {
		t.Fatalf("products = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("products = %v, want %v", got, want)
		}
	}
	// Without ARMWIN in the catalog the bare suffix is just a letter, so all
	// four codes stand on their own.
	got = collapseFacingFamilies(products, func(string) bool { return false })
	if len(got) != len(products) {
		t.Fatalf("products = %v, want every code kept when no bare suffix resolves", got)
	}
}

// Ordinary buttons that share nothing are never collapsed.
func TestCollapseFacingFamiliesKeepsUnrelatedButtons(t *testing.T) {
	products := []string{"ARMSOLAR", "ARMMEX", "ARMRAD", "ARMLLT"}
	got := collapseFacingFamilies(products, nil)
	if len(got) != len(products) {
		t.Fatalf("products = %v, want every unrelated button kept", got)
	}
	for i := range products {
		if got[i] != products[i] {
			t.Fatalf("products = %v, want %v", got, products)
		}
	}
}
