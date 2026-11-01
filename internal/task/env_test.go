package task

import (
	"reflect"
	"testing"
)

func TestEnvListSortsByKey(t *testing.T) {
	got := envList(map[string]string{"A0": "x", "A": "y", "B": "z=1"})
	want := []string{"A=y", "A0=x", "B=z=1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("envList = %q, want %q", got, want)
	}
}
