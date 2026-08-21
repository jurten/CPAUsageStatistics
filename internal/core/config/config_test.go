package config

import (
	"strings"
	"testing"
)

func TestQuotaPollIntervalAllowsOneDay(t *testing.T) {
	cfg := Default()
	cfg.QuotaPollIntervalSec = 24 * 60 * 60
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
}

func TestQuotaPollIntervalRejectsMoreThanOneDay(t *testing.T) {
	cfg := Default()
	cfg.QuotaPollIntervalSec = 24*60*60 + 1
	err := cfg.Normalize()
	if err == nil || !strings.Contains(err.Error(), "86400") {
		t.Fatalf("normalize error = %v", err)
	}
}
