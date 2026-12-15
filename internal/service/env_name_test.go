package service

import (
	"errors"
	"testing"

	"github.com/dumhouse/clavis/internal/store"
)

func TestCheckEnvNameUnique(t *testing.T) {
	envs := []store.Environment{{ID: "a", Name: "Staging"}, {ID: "b", Name: "Production"}}
	if err := checkEnvNameUnique(envs, "", " staging "); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict for duplicate name, got %v", err)
	}
	if err := checkEnvNameUnique(envs, "a", "STAGING"); err != nil {
		t.Fatalf("renaming to own name must pass, got %v", err)
	}
	if err := checkEnvNameUnique(envs, "", "QA"); err != nil {
		t.Fatalf("unique name must pass, got %v", err)
	}
}
