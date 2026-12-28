package domain

import "testing"

func TestNewIDIsOpaqueAndUnique(t *testing.T) {
	first, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) < 20 || first[:2] != "k_" {
		t.Fatalf("unexpected IDs: %q and %q", first, second)
	}
}
