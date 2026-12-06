package db

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestServiceResourcesLifecycleAndOwnership(t *testing.T) {
	s := newTestStore(t)
	partner, owner, _ := chatShop(t, s)
	otherPartner, _, _ := chatShop(t, s)
	listing := mustPublishedBookableService(t, s, owner, "resource-lifecycle")

	resources, err := s.ListServiceResources(t.Context(), listing.ID, false)
	chatMust(t, err)
	if len(resources) != 1 || resources[0].Name != "Primary resource" || !resources[0].Active {
		t.Fatalf("default resources = %+v", resources)
	}

	_, err = s.CreateServiceResource(t.Context(), partner, listing.ID, " Primary resource ")
	chatWantError(t, err, ErrUniqueConstraint)
	_, err = s.CreateServiceResource(t.Context(), otherPartner, listing.ID, "Intruder resource")
	chatWantError(t, err, ErrServiceNotFound)

	second, err := s.CreateServiceResource(t.Context(), partner, listing.ID, "  Chair 2  ")
	chatMust(t, err)
	if second.Name != "Chair 2" || !second.Active || second.ServiceListingID != listing.ID {
		t.Fatalf("created resource = %+v", second)
	}
	resources, err = s.ListServiceResources(t.Context(), listing.ID, false)
	chatMust(t, err)
	if len(resources) != 2 || resources[0].ID >= resources[1].ID {
		t.Fatalf("resources not ordered by id: %+v", resources)
	}

	renamed, err := s.UpdateServiceResource(t.Context(), partner, listing.ID, second.ID, "Senior chair", true)
	chatMust(t, err)
	if renamed.Name != "Senior chair" || !renamed.Active {
		t.Fatalf("renamed resource = %+v", renamed)
	}
	_, err = s.UpdateServiceResource(t.Context(), otherPartner, listing.ID, second.ID, "Stolen chair", true)
	chatWantError(t, err, ErrServiceNotFound)

	deactivated, err := s.UpdateServiceResource(t.Context(), partner, listing.ID, resources[0].ID, resources[0].Name, false)
	chatMust(t, err)
	if deactivated.Active {
		t.Fatalf("default resource stayed active: %+v", deactivated)
	}
	_, err = s.UpdateServiceResource(t.Context(), partner, listing.ID, second.ID, second.Name, false)
	if !errors.Is(err, ErrLastActiveResource) || !errors.Is(err, ErrServiceBookingUnavailable) {
		t.Fatalf("last active resource error = %v", err)
	}

	active, err := s.ListServiceResources(t.Context(), listing.ID, false)
	chatMust(t, err)
	if len(active) != 1 || active[0].ID != second.ID {
		t.Fatalf("active resources = %+v", active)
	}
	all, err := s.ListServiceResources(t.Context(), listing.ID, true)
	chatMust(t, err)
	if len(all) != 2 || all[0].ID != resources[0].ID || all[1].ID != second.ID {
		t.Fatalf("all resources = %+v", all)
	}

	_, err = s.CreateServiceResource(t.Context(), partner, listing.ID, "   ")
	chatWantError(t, err, ErrServiceResourceInvalid)
	_, err = s.CreateServiceResource(t.Context(), partner, listing.ID, strings.Repeat("x", 81))
	chatWantError(t, err, ErrServiceResourceInvalid)
}

func TestListServiceResourcesForPartnerScopesTenant(t *testing.T) {
	s := newTestStore(t)
	partner, owner, _ := chatShop(t, s)
	otherPartner, _, _ := chatShop(t, s)
	listing := mustPublishedBookableService(t, s, owner, "resource-tenant")

	resources, err := s.ListServiceResourcesForPartner(t.Context(), partner, listing.ID, true)
	chatMust(t, err)
	if len(resources) != 1 || resources[0].ServiceListingID != listing.ID {
		t.Fatalf("partner resources = %+v", resources)
	}

	_, err = s.ListServiceResourcesForPartner(t.Context(), otherPartner, listing.ID, true)
	chatWantError(t, err, ErrServiceNotFound)

	_, err = s.ListServiceResourcesForPartner(t.Context(), partner, 0, true)
	chatWantError(t, err, ErrServiceNotFound)

	if _, err := s.DB.Exec(`UPDATE partners SET status='suspended' WHERE id=$1`, partner); err != nil {
		t.Fatalf("suspend partner: %v", err)
	}
	_, err = s.ListServiceResourcesForPartner(t.Context(), partner, listing.ID, true)
	chatWantError(t, err, ErrServiceNotFound)
}

func TestServiceResourcesAllowConcurrentBookingsOnDifferentResources(t *testing.T) {
	s := newTestStore(t)
	partner, owner, _ := chatShop(t, s)
	listing := mustPublishedBookableService(t, s, owner, "resource-booking")

	resources, err := s.ListServiceResources(t.Context(), listing.ID, false)
	chatMust(t, err)
	if len(resources) != 1 {
		t.Fatalf("default resources = %+v", resources)
	}
	second, err := s.CreateServiceResource(t.Context(), partner, listing.ID, "Chair 2")
	chatMust(t, err)
	first := resources[0]

	buyer1 := mustCreateUser(t, s, RoleUser)
	buyer2 := mustCreateUser(t, s, RoleUser)
	slot := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Hour)

	type requestResult struct {
		booking *ServiceBooking
		err     error
	}
	results := make(chan requestResult, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, request := range []struct {
		resource ServiceResource
		buyer    int
		key      string
		hash     string
	}{
		{first, buyer1, "resource-booking-key-0001", "resource-booking-1"},
		{second, buyer2, "resource-booking-key-0002", "resource-booking-2"},
	} {
		wg.Go(func() {
			<-start
			booking, err := s.RequestServiceBookingForResource(
				t.Context(), listing.ID, request.resource.ID, request.buyer, listing.Version,
				slot, request.key, testBookingHash(request.hash),
			)
			results <- requestResult{booking: booking, err: err}
		})
	}
	close(start)
	wg.Wait()
	close(results)

	for result := range results {
		if result.err != nil {
			t.Fatalf("different-resource booking failed: %v", result.err)
		}
		if result.booking.ResourceID != first.ID && result.booking.ResourceID != second.ID {
			t.Fatalf("booking resource = %d", result.booking.ResourceID)
		}
		if result.booking.ResourceName == "" {
			t.Fatalf("booking resource name was not populated: %+v", result.booking)
		}
	}

	buyer3 := mustCreateUser(t, s, RoleUser)
	_, err = s.RequestServiceBookingForResource(
		t.Context(), listing.ID, first.ID, buyer3, listing.Version, slot,
		"resource-booking-key-0003", testBookingHash("resource-booking-3"),
	)
	chatWantError(t, err, ErrServiceBookingConflict)

	// The legacy entry point still selects the first active resource.
	buyer4 := mustCreateUser(t, s, RoleUser)
	_, err = s.RequestServiceBooking(
		t.Context(), buyer4, listing.ID, listing.Version, slot,
		"resource-booking-key-0004", testBookingHash("resource-booking-4"),
	)
	chatWantError(t, err, ErrServiceBookingConflict)
}

func TestServiceBookingIntervalsForResourceIsolatesResources(t *testing.T) {
	s := newTestStore(t)
	partner, owner, _ := chatShop(t, s)
	listing := mustPublishedBookableService(t, s, owner, "resource-intervals")

	resources, err := s.ListServiceResources(t.Context(), listing.ID, false)
	chatMust(t, err)
	if len(resources) != 1 {
		t.Fatalf("default resources = %+v", resources)
	}
	first := resources[0]
	second, err := s.CreateServiceResource(t.Context(), partner, listing.ID, "Chair 2")
	chatMust(t, err)

	firstSlot := time.Now().UTC().Add(72 * time.Hour).Truncate(time.Hour)
	secondSlot := firstSlot.Add(3 * time.Hour)
	buyer1 := mustCreateUser(t, s, RoleUser)
	buyer2 := mustCreateUser(t, s, RoleUser)
	_, err = s.RequestServiceBookingForResource(
		t.Context(), listing.ID, first.ID, buyer1, listing.Version, firstSlot,
		"resource-interval-key-0001", testBookingHash("resource-interval-1"),
	)
	chatMust(t, err)
	_, err = s.RequestServiceBookingForResource(
		t.Context(), listing.ID, second.ID, buyer2, listing.Version, secondSlot,
		"resource-interval-key-0002", testBookingHash("resource-interval-2"),
	)
	chatMust(t, err)

	firstIntervals, err := s.ServiceBookingIntervalsForResource(
		t.Context(), listing.ID, first.ID, firstSlot.Add(-time.Hour), firstSlot.Add(2*time.Hour),
	)
	chatMust(t, err)
	if len(firstIntervals) != 1 || !firstIntervals[0].StartsAt.Equal(firstSlot) {
		t.Fatalf("first resource intervals = %+v", firstIntervals)
	}
	secondIntervals, err := s.ServiceBookingIntervalsForResource(
		t.Context(), listing.ID, second.ID, secondSlot.Add(-time.Hour), secondSlot.Add(2*time.Hour),
	)
	chatMust(t, err)
	if len(secondIntervals) != 1 || !secondIntervals[0].StartsAt.Equal(secondSlot) {
		t.Fatalf("second resource intervals = %+v", secondIntervals)
	}

	// The listing-level view follows the first active resource.
	defaultIntervals, err := s.ServiceBookingIntervals(
		t.Context(), listing.ID, firstSlot.Add(-time.Hour), secondSlot.Add(2*time.Hour),
	)
	chatMust(t, err)
	if len(defaultIntervals) != 1 || !defaultIntervals[0].StartsAt.Equal(firstSlot) {
		t.Fatalf("default resource intervals = %+v", defaultIntervals)
	}
}

func TestServiceBookingIntervalsForResourceValidatesOwnershipAndActiveState(t *testing.T) {
	s := newTestStore(t)
	partner, owner, _ := chatShop(t, s)
	listing := mustPublishedBookableService(t, s, owner, "resource-interval-validation")
	resources, err := s.ListServiceResources(t.Context(), listing.ID, false)
	chatMust(t, err)
	first := resources[0]
	second, err := s.CreateServiceResource(t.Context(), partner, listing.ID, "Chair 2")
	chatMust(t, err)
	third, err := s.CreateServiceResource(t.Context(), partner, listing.ID, "Chair 3")
	chatMust(t, err)

	from := time.Now().UTC().Add(24 * time.Hour)
	to := from.Add(2 * time.Hour)
	_, err = s.ServiceBookingIntervalsForResource(t.Context(), listing.ID, 1<<30, from, to)
	chatWantError(t, err, ErrServiceNotFound)

	otherListing := mustPublishedBookableService(t, s, owner, "resource-interval-other")
	_, err = s.ServiceBookingIntervalsForResource(t.Context(), otherListing.ID, first.ID, from, to)
	chatWantError(t, err, ErrServiceNotFound)

	if _, err := s.UpdateServiceResource(t.Context(), partner, listing.ID, second.ID, second.Name, false); err != nil {
		t.Fatalf("deactivate second resource: %v", err)
	}
	_, err = s.ServiceBookingIntervalsForResource(t.Context(), listing.ID, second.ID, from, to)
	chatWantError(t, err, ErrServiceResourceInvalid)

	if third.ID <= 0 || !third.Active {
		t.Fatalf("third resource = %+v", third)
	}
	_, err = s.ServiceBookingIntervalsForResource(t.Context(), listing.ID, third.ID, from, to)
	chatMust(t, err)
}
