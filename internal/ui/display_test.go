package ui

import "testing"

func TestStatusLabel(t *testing.T) {
	for raw, want := range map[string]string{
		"assigned":         "Assigned",
		"picked_up":        "Picked up",
		"out_for_delivery": "Out for delivery",
		"delivery_failed":  "Delivery failed",
		"shipped":          "Shipped",
		"unknown_status":   "unknown status",
	} {
		if got := StatusLabel(raw); got != want {
			t.Errorf("StatusLabel(%q) = %q, want %q", raw, got, want)
		}
	}
}
