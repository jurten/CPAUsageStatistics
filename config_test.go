package main

import (
	"strings"
	"testing"
)

func TestQuotaPollIntervalAllowsOneDay(t *testing.T) {
	cfg := defaultConfig()
	cfg.QuotaPollIntervalSec = 24 * 60 * 60
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
}

func TestQuotaPollIntervalRejectsMoreThanOneDay(t *testing.T) {
	cfg := defaultConfig()
	cfg.QuotaPollIntervalSec = 24*60*60 + 1
	err := cfg.normalize()
	if err == nil || !strings.Contains(err.Error(), "86400") {
		t.Fatalf("normalize error = %v", err)
	}
}
