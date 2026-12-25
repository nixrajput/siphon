package postgres

import (
	"reflect"
	"testing"

	"github.com/nixrajput/siphon/internal/driver"
)

func TestBuildRestoreArgs_Defaults(t *testing.T) {
	got := buildRestoreArgs(
		driver.Profile{Host: "h", Port: 5432, User: "u", Database: "d"},
		driver.RestoreOpts{},
	)
	want := []string{
		"-d", "host=h port=5432 user=u dbname=d",
		"--no-owner", "--no-acl", "--verbose",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v; want %v", got, want)
	}
}

func TestBuildRestoreArgs_CleanAndTables(t *testing.T) {
	got := buildRestoreArgs(
		driver.Profile{Host: "h", Port: 5432, User: "u", Database: "d"},
		driver.RestoreOpts{
			Clean:        true,
			TargetTables: []string{"users", "orders"},
		},
	)
	want := []string{
		"-d", "host=h port=5432 user=u dbname=d",
		"--no-owner", "--no-acl", "--verbose",
		"--clean", "--if-exists",
		"-t", "users", "-t", "orders",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v; want %v", got, want)
	}
}
