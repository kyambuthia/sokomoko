package db

import (
	"strings"
	"testing"
)

func TestSeedDemoServicesCopySupportsBookingFlow(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.CreatePartner(t.Context(), Partner{Name: "Urban Goods", Slug: "urban_goods", Status: "active"}); err != nil {
		t.Fatalf("create partner: %v", err)
	}
	if err := s.SeedDemoServices(t.Context()); err != nil {
		t.Fatalf("seed demo services: %v", err)
	}

	rows, err := s.DB.QueryContext(t.Context(),
		"SELECT description FROM service_listings WHERE slug LIKE 'demo-%' ORDER BY slug")
	if err != nil {
		t.Fatalf("query demo services: %v", err)
	}
	defer rows.Close()

	count := 0
	for rows.Next() {
		var description string
		if err := rows.Scan(&description); err != nil {
			t.Fatalf("scan description: %v", err)
		}
		count++
		if !strings.Contains(description, "booking flow") {
			t.Fatalf("description %q does not mention the booking flow", description)
		}
		if strings.Contains(strings.ToLower(description), "no appointments are accepted") ||
			strings.Contains(strings.ToLower(description), "no actual provider will visit") {
			t.Fatalf("description %q contradicts the enabled booking form", description)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate demo services: %v", err)
	}
	if count != 3 {
		t.Fatalf("demo services = %d, want 3", count)
	}
}
