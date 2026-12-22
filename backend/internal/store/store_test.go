package store

import "testing"

func TestMigrationsAreNumberedInOrder(t *testing.T) {
	all, err := list()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		t.Fatal("no migrations are embedded")
	}
}

func TestVector(t *testing.T) {
	if got := Vector([]float32{0.5, -1, 0}); got != "[0.5,-1,0]" {
		t.Errorf("got %s", got)
	}
}
