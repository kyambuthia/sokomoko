package booking

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
)

type mockBookingStore struct {
	publicServiceFn                      func(context.Context, string) (*db.ServiceListing, error)
	requestServiceBookingFn              func(context.Context, int, int, int, time.Time, string, []byte) (*db.ServiceBooking, error)
	requestServiceBookingForResourceFn   func(context.Context, int, int64, int, int, time.Time, string, []byte) (*db.ServiceBooking, error)
	serviceBookingByIdempotencyFn        func(context.Context, int, string, []byte) (*db.ServiceBooking, error)
	serviceBookingsForCustomerFn         func(context.Context, int, int, int) ([]db.ServiceBooking, int, error)
	serviceBookingsForPartnerFn          func(context.Context, int, int, int) ([]db.ServiceBooking, int, error)
	transitionServiceBookingFn           func(context.Context, int, int, string, string, int64) error
	serviceBookingIntervalsFn            func(context.Context, int, time.Time, time.Time) ([]db.ServiceBookingInterval, error)
	serviceBookingIntervalsForResourceFn func(context.Context, int, int64, time.Time, time.Time) ([]db.ServiceBookingInterval, error)
	listServiceResourcesFn               func(context.Context, int, bool) ([]db.ServiceResource, error)
	listServiceResourcesForPartnerFn     func(context.Context, int, int, bool) ([]db.ServiceResource, error)
	createServiceResourceFn              func(context.Context, int, int, string) (db.ServiceResource, error)
	updateServiceResourceFn              func(context.Context, int, int, int64, string, bool) (db.ServiceResource, error)
}

func (m *mockBookingStore) PublicService(ctx context.Context, slug string) (*db.ServiceListing, error) {
	if m.publicServiceFn != nil {
		return m.publicServiceFn(ctx, slug)
	}
	return nil, nil
}

func (m *mockBookingStore) RequestServiceBooking(ctx context.Context, customerID, serviceID, version int, startsAt time.Time, key string, hash []byte) (*db.ServiceBooking, error) {
	if m.requestServiceBookingFn != nil {
		return m.requestServiceBookingFn(ctx, customerID, serviceID, version, startsAt, key, hash)
	}
	return nil, nil
}

func (m *mockBookingStore) RequestServiceBookingForResource(ctx context.Context, listingID int, resourceID int64, customerID, version int, startsAt time.Time, key string, hash []byte) (*db.ServiceBooking, error) {
	if m.requestServiceBookingForResourceFn != nil {
		return m.requestServiceBookingForResourceFn(ctx, listingID, resourceID, customerID, version, startsAt, key, hash)
	}
	if m.requestServiceBookingFn != nil {
		return m.requestServiceBookingFn(ctx, customerID, listingID, version, startsAt, key, hash)
	}
	return nil, nil
}

func (m *mockBookingStore) ServiceBookingByIdempotency(ctx context.Context, customerID int, key string, hash []byte) (*db.ServiceBooking, error) {
	if m.serviceBookingByIdempotencyFn != nil {
		return m.serviceBookingByIdempotencyFn(ctx, customerID, key, hash)
	}
	return nil, nil
}

func (m *mockBookingStore) ServiceBookingsForCustomer(ctx context.Context, customerID, limit, offset int) ([]db.ServiceBooking, int, error) {
	if m.serviceBookingsForCustomerFn != nil {
		return m.serviceBookingsForCustomerFn(ctx, customerID, limit, offset)
	}
	return nil, 0, nil
}

func (m *mockBookingStore) ServiceBookingsForPartner(ctx context.Context, partnerUserID, limit, offset int) ([]db.ServiceBooking, int, error) {
	if m.serviceBookingsForPartnerFn != nil {
		return m.serviceBookingsForPartnerFn(ctx, partnerUserID, limit, offset)
	}
	return nil, 0, nil
}

func (m *mockBookingStore) TransitionServiceBooking(ctx context.Context, actorID, bookingID int, role, status string, version int64) error {
	if m.transitionServiceBookingFn != nil {
		return m.transitionServiceBookingFn(ctx, actorID, bookingID, role, status, version)
	}
	return nil
}

func (m *mockBookingStore) ServiceBookingIntervals(ctx context.Context, serviceID int, from, to time.Time) ([]db.ServiceBookingInterval, error) {
	if m.serviceBookingIntervalsFn != nil {
		return m.serviceBookingIntervalsFn(ctx, serviceID, from, to)
	}
	return nil, nil
}

func (m *mockBookingStore) ServiceBookingIntervalsForResource(ctx context.Context, serviceID int, resourceID int64, from, to time.Time) ([]db.ServiceBookingInterval, error) {
	if m.serviceBookingIntervalsForResourceFn != nil {
		return m.serviceBookingIntervalsForResourceFn(ctx, serviceID, resourceID, from, to)
	}
	if m.serviceBookingIntervalsFn != nil {
		return m.serviceBookingIntervalsFn(ctx, serviceID, from, to)
	}
	return nil, nil
}

func (m *mockBookingStore) ListServiceResources(ctx context.Context, listingID int, includeInactive bool) ([]db.ServiceResource, error) {
	if m.listServiceResourcesFn != nil {
		return m.listServiceResourcesFn(ctx, listingID, includeInactive)
	}
	return nil, nil
}

func (m *mockBookingStore) ListServiceResourcesForPartner(ctx context.Context, partnerID, listingID int, includeInactive bool) ([]db.ServiceResource, error) {
	if m.listServiceResourcesForPartnerFn != nil {
		return m.listServiceResourcesForPartnerFn(ctx, partnerID, listingID, includeInactive)
	}
	return nil, nil
}

func (m *mockBookingStore) CreateServiceResource(ctx context.Context, partnerID, listingID int, name string) (db.ServiceResource, error) {
	if m.createServiceResourceFn != nil {
		return m.createServiceResourceFn(ctx, partnerID, listingID, name)
	}
	return db.ServiceResource{}, nil
}

func (m *mockBookingStore) UpdateServiceResource(ctx context.Context, partnerID, listingID int, resourceID int64, name string, active bool) (db.ServiceResource, error) {
	if m.updateServiceResourceFn != nil {
		return m.updateServiceResourceFn(ctx, partnerID, listingID, resourceID, name, active)
	}
	return db.ServiceResource{}, nil
}

func TestRequestValidation(t *testing.T) {
	ctx := context.Background()

	t.Run("non-user actor forbidden", func(t *testing.T) {
		svc := New(&mockBookingStore{})

		actors := []*Actor{
			nil,
			{ID: 0, Role: domain.RoleUser},
			{ID: 1, Role: domain.RolePartner},
			{ID: 2, Role: domain.RoleAdmin},
		}
		for _, a := range actors {
			_, err := svc.Request(ctx, a, "haircut", "2026-12-01T10:00", 1, "valid-idempotency-key-12345")
			if !errors.Is(err, ErrForbidden) {
				t.Fatalf("expected ErrForbidden for actor %+v, got %v", a, err)
			}
		}
	})

	t.Run("invalid parameters return ErrInvalid without db calls", func(t *testing.T) {
		svc := New(&mockBookingStore{
			serviceBookingByIdempotencyFn: func(ctx context.Context, customerID int, key string, hash []byte) (*db.ServiceBooking, error) {
				t.Fatal("store must not be called")
				return nil, nil
			},
		})
		actor := &Actor{ID: 1, Role: domain.RoleUser}

		// Invalid slug
		if _, err := svc.Request(ctx, actor, "invalid slug with spaces", "2026-12-01T10:00", 1, "valid-idempotency-key-12345"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for invalid slug, got %v", err)
		}

		// Invalid listing version
		if _, err := svc.Request(ctx, actor, "haircut", "2026-12-01T10:00", 0, "valid-idempotency-key-12345"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for version <= 0, got %v", err)
		}

		// Untrimmed or too short idempotency key
		if _, err := svc.Request(ctx, actor, "haircut", "2026-12-01T10:00", 1, "short"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for short idempotency key, got %v", err)
		}
		if _, err := svc.Request(ctx, actor, "haircut", "2026-12-01T10:00", 1, "  valid-idempotency-key-12345  "); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for untrimmed idempotency key, got %v", err)
		}
		// Rune count, not byte count, must match PostgreSQL char_length: eight
		// multibyte runes are 16+ bytes but still too short.
		if _, err := svc.Request(ctx, actor, "haircut", "2026-12-01T10:00", 1, strings.Repeat("界", 8)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for a key shorter than 16 runes, got %v", err)
		}
	})

	t.Run("idempotency returns existing request", func(t *testing.T) {
		actor := &Actor{ID: 10, Role: domain.RoleUser}
		existingBooking := &db.ServiceBooking{
			ID:               42,
			CustomerID:       10,
			ServiceListingID: 5,
			Status:           "requested",
		}
		svc := New(&mockBookingStore{
			serviceBookingByIdempotencyFn: func(ctx context.Context, customerID int, key string, hash []byte) (*db.ServiceBooking, error) {
				return existingBooking, nil
			},
		})

		got, err := svc.Request(ctx, actor, "haircut", "2026-12-01T10:00", 1, "valid-idempotency-key-12345")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != existingBooking {
			t.Fatalf("expected %v, got %v", existingBooking, got)
		}
	})

	t.Run("listing changed returns ErrListingChanged", func(t *testing.T) {
		actor := &Actor{ID: 10, Role: domain.RoleUser}
		svc := New(&mockBookingStore{
			serviceBookingByIdempotencyFn: func(ctx context.Context, customerID int, key string, hash []byte) (*db.ServiceBooking, error) {
				return nil, nil
			},
			publicServiceFn: func(ctx context.Context, slug string) (*db.ServiceListing, error) {
				return &db.ServiceListing{
					ID:              5,
					Slug:            slug,
					Version:         2, // customer expected version 1
					Timezone:        "UTC",
					DurationMinutes: 30,
				}, nil
			},
		})

		_, err := svc.Request(ctx, actor, "haircut", "2026-12-01T10:00", 1, "valid-idempotency-key-12345")
		if !errors.Is(err, ErrListingChanged) {
			t.Fatalf("expected ErrListingChanged, got %v", err)
		}
	})

	t.Run("maps store error codes", func(t *testing.T) {
		actor := &Actor{ID: 10, Role: domain.RoleUser}
		futureTime := time.Now().Add(48 * time.Hour).UTC().Format("2006-01-02T15:04")

		tests := []struct {
			storeErr error
			wantErr  error
		}{
			{db.ErrServiceBookingConflict, ErrTimeConflict},
			{db.ErrServiceBookingUnavailable, ErrUnavailable},
			{db.ErrServiceBookingIdempotencyConflict, ErrIdempotencyConflict},
			{db.ErrServiceBookingForbidden, ErrForbidden},
			{db.ErrServiceBookingInvalidRequest, ErrInvalid},
			{db.ErrServiceConflict, ErrListingChanged},
		}

		for _, tc := range tests {
			svc := New(&mockBookingStore{
				serviceBookingByIdempotencyFn: func(ctx context.Context, customerID int, key string, hash []byte) (*db.ServiceBooking, error) {
					return nil, nil
				},
				publicServiceFn: func(ctx context.Context, slug string) (*db.ServiceListing, error) {
					return &db.ServiceListing{
						ID:              5,
						Slug:            slug,
						Version:         1,
						Timezone:        "UTC",
						DurationMinutes: 30,
					}, nil
				},
				requestServiceBookingFn: func(ctx context.Context, customerID, serviceID, version int, startsAt time.Time, key string, hash []byte) (*db.ServiceBooking, error) {
					return nil, tc.storeErr
				},
			})

			_, err := svc.Request(ctx, actor, "haircut", futureTime, 1, "valid-idempotency-key-12345")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected error %v for store error %v, got %v", tc.wantErr, tc.storeErr, err)
			}
		}
	})
}

func TestForCustomerAndForPartner(t *testing.T) {
	ctx := context.Background()

	t.Run("ForCustomer role check and paging", func(t *testing.T) {
		svc := New(&mockBookingStore{})

		if _, _, err := svc.ForCustomer(ctx, &Actor{ID: 1, Role: domain.RolePartner}, 1, 10); !errors.Is(err, ErrForbidden) {
			t.Fatalf("expected ErrForbidden for partner actor")
		}
		if _, _, err := svc.ForCustomer(ctx, &Actor{ID: 1, Role: domain.RoleUser}, 0, 10); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for page < 1")
		}
		if _, _, err := svc.ForCustomer(ctx, &Actor{ID: 1, Role: domain.RoleUser}, 1, 100); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for limit > 50")
		}
	})

	t.Run("ForPartner role check and paging", func(t *testing.T) {
		svc := New(&mockBookingStore{})

		if _, _, err := svc.ForPartner(ctx, &Actor{ID: 1, Role: domain.RoleUser}, 1, 10); !errors.Is(err, ErrForbidden) {
			t.Fatalf("expected ErrForbidden for customer actor")
		}
		if _, _, err := svc.ForPartner(ctx, &Actor{ID: 1, Role: domain.RolePartner}, 0, 10); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for page < 1")
		}
		if _, _, err := svc.ForPartner(ctx, &Actor{ID: 1, Role: domain.RolePartner}, 1, 100); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for limit > 50")
		}
	})
}

func TestCancelAndRespondTransitions(t *testing.T) {
	ctx := context.Background()

	t.Run("Cancel role check and mapping", func(t *testing.T) {
		svc := New(&mockBookingStore{
			transitionServiceBookingFn: func(ctx context.Context, actorID, bookingID int, role, status string, version int64) error {
				if status != "cancelled" {
					t.Fatalf("expected status cancelled, got %s", status)
				}
				return db.ErrServiceBookingVersionConflict
			},
		})

		// Non-user
		if err := svc.Cancel(ctx, &Actor{ID: 1, Role: domain.RolePartner}, 10, 1); !errors.Is(err, ErrForbidden) {
			t.Fatalf("expected ErrForbidden")
		}
		// Invalid params
		if err := svc.Cancel(ctx, &Actor{ID: 1, Role: domain.RoleUser}, 0, 1); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid")
		}
		// Version conflict mapped
		if err := svc.Cancel(ctx, &Actor{ID: 1, Role: domain.RoleUser}, 10, 1); !errors.Is(err, ErrVersionConflict) {
			t.Fatalf("expected ErrVersionConflict, got %v", err)
		}
	})

	t.Run("Respond actions and role check", func(t *testing.T) {
		var lastStatus string
		svc := New(&mockBookingStore{
			transitionServiceBookingFn: func(ctx context.Context, actorID, bookingID int, role, status string, version int64) error {
				lastStatus = status
				return nil
			},
		})
		actor := &Actor{ID: 5, Role: domain.RolePartner}

		// Non-partner
		if err := svc.Respond(ctx, &Actor{ID: 5, Role: domain.RoleUser}, 10, 1, "confirm"); !errors.Is(err, ErrForbidden) {
			t.Fatalf("expected ErrForbidden")
		}

		// Invalid action
		if err := svc.Respond(ctx, actor, 10, 1, "fly_to_moon"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid")
		}

		actions := map[string]string{
			"confirm":  "confirmed",
			"reject":   "rejected",
			"cancel":   "cancelled",
			"start":    "in_progress",
			"complete": "completed",
			"no_show":  "no_show",
		}
		for action, expectedStatus := range actions {
			if err := svc.Respond(ctx, actor, 10, 1, action); err != nil {
				t.Fatalf("unexpected error for action %s: %v", action, err)
			}
			if lastStatus != expectedStatus {
				t.Fatalf("for action %s expected status %s, got %s", action, expectedStatus, lastStatus)
			}
		}
	})
}

func TestAvailabilityForResource(t *testing.T) {
	ctx := context.Background()
	weeklyHours := make([]db.ServiceWeeklyHour, 0, 7)
	for weekday := 0; weekday < 7; weekday++ {
		weeklyHours = append(weeklyHours, db.ServiceWeeklyHour{
			Weekday: weekday, OpensAt: "09:00", ClosesAt: "17:00",
		})
	}

	var gotListingID int
	var gotResourceID int64 = -1
	svc := New(&mockBookingStore{
		publicServiceFn: func(ctx context.Context, listingSlug string) (*db.ServiceListing, error) {
			return &db.ServiceListing{
				ID: 5, Slug: listingSlug, Version: 3, Timezone: "UTC",
				DurationMinutes: 30, WeeklyHours: weeklyHours,
			}, nil
		},
		serviceBookingIntervalsForResourceFn: func(ctx context.Context, listingID int, resourceID int64, from, to time.Time) ([]db.ServiceBookingInterval, error) {
			gotListingID, gotResourceID = listingID, resourceID
			return []db.ServiceBookingInterval{{
				StartsAt: time.Date(2099, 1, 1, 9, 0, 0, 0, time.UTC),
				EndsAt:   time.Date(2099, 1, 1, 10, 0, 0, 0, time.UTC),
			}}, nil
		},
	})

	got, err := svc.AvailabilityForResource(ctx, "haircut", "2099-01-01", 7)
	if err != nil {
		t.Fatalf("AvailabilityForResource: %v", err)
	}
	if gotListingID != 5 || gotResourceID != 7 {
		t.Fatalf("intervals call = listing %d resource %d, want 5 and 7", gotListingID, gotResourceID)
	}
	if got.ListingVersion != 3 || got.Date != "2099-01-01" || len(got.Slots) == 0 {
		t.Fatalf("availability = %+v", got)
	}
	if got.Slots[0].LocalStart != "2099-01-01T10:00" {
		t.Fatalf("first available start = %q, want 2099-01-01T10:00", got.Slots[0].LocalStart)
	}

	gotResourceID = -1
	if _, err := svc.Availability(ctx, "haircut", "2099-01-01"); err != nil {
		t.Fatalf("Availability: %v", err)
	}
	if gotResourceID != 0 {
		t.Fatalf("Availability resource ID = %d, want 0", gotResourceID)
	}

	if _, err := svc.AvailabilityForResource(ctx, "haircut", "2099-01-01", -1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative resource ID error = %v, want ErrInvalid", err)
	}

	missingResourceSvc := New(&mockBookingStore{
		publicServiceFn: func(context.Context, string) (*db.ServiceListing, error) {
			return &db.ServiceListing{
				ID: 5, Slug: "haircut", Version: 3, Timezone: "UTC",
				DurationMinutes: 30, WeeklyHours: weeklyHours,
			}, nil
		},
		serviceBookingIntervalsForResourceFn: func(context.Context, int, int64, time.Time, time.Time) ([]db.ServiceBookingInterval, error) {
			return nil, db.ErrServiceNotFound
		},
	})
	if _, err := missingResourceSvc.AvailabilityForResource(ctx, "haircut", "2099-01-01", 404); !errors.Is(err, domain.ErrServiceNotFound) {
		t.Fatalf("missing resource error = %v, want ErrServiceNotFound", err)
	}

	inactiveResourceSvc := New(&mockBookingStore{
		publicServiceFn: func(context.Context, string) (*db.ServiceListing, error) {
			return &db.ServiceListing{
				ID: 5, Slug: "haircut", Version: 3, Timezone: "UTC",
				DurationMinutes: 30, WeeklyHours: weeklyHours,
			}, nil
		},
		serviceBookingIntervalsForResourceFn: func(context.Context, int, int64, time.Time, time.Time) ([]db.ServiceBookingInterval, error) {
			return nil, db.ErrServiceResourceInvalid
		},
	})
	if _, err := inactiveResourceSvc.AvailabilityForResource(ctx, "haircut", "2099-01-01", 404); !errors.Is(err, ErrInvalid) {
		t.Fatalf("inactive resource error = %v, want ErrInvalid", err)
	}
}

func TestRequestForResource(t *testing.T) {
	ctx := context.Background()
	actor := &Actor{ID: 10, Role: domain.RoleUser}
	localStart := time.Now().Add(48 * time.Hour).UTC().Format(localMinuteLayout)
	const idempotencyKey = "valid-idempotency-key-12345"
	var gotListingID int
	var gotResourceID int64
	var gotCustomerID, gotVersion int
	var gotStartsAt time.Time
	var gotHash []byte

	svc := New(&mockBookingStore{
		serviceBookingByIdempotencyFn: func(ctx context.Context, customerID int, key string, hash []byte) (*db.ServiceBooking, error) {
			return nil, nil
		},
		publicServiceFn: func(ctx context.Context, listingSlug string) (*db.ServiceListing, error) {
			return &db.ServiceListing{
				ID: 5, Slug: listingSlug, Version: 1, Timezone: "UTC", DurationMinutes: 30,
			}, nil
		},
		requestServiceBookingForResourceFn: func(ctx context.Context, listingID int, resourceID int64, customerID, version int, startsAt time.Time, key string, hash []byte) (*db.ServiceBooking, error) {
			gotListingID, gotResourceID = listingID, resourceID
			gotCustomerID, gotVersion, gotStartsAt = customerID, version, startsAt
			gotHash = append([]byte(nil), hash...)
			return &db.ServiceBooking{ID: 99, ServiceListingID: listingID, ResourceID: resourceID}, nil
		},
	})

	got, err := svc.RequestForResource(ctx, actor, "haircut", 1, 7, localStart, idempotencyKey)
	if err != nil {
		t.Fatalf("RequestForResource: %v", err)
	}
	if got.ID != 99 || got.ResourceID != 7 {
		t.Fatalf("booking = %+v", got)
	}
	if gotListingID != 5 || gotResourceID != 7 || gotCustomerID != actor.ID || gotVersion != 1 {
		t.Fatalf("request args = listing %d resource %d customer %d version %d",
			gotListingID, gotResourceID, gotCustomerID, gotVersion)
	}
	if !gotStartsAt.After(time.Now().UTC()) {
		t.Fatalf("starts at = %v, want future", gotStartsAt)
	}
	resourceHash := append([]byte(nil), gotHash...)

	if _, err := svc.Request(ctx, actor, "haircut", localStart, 1, idempotencyKey); err != nil {
		t.Fatalf("Request: %v", err)
	}
	if gotResourceID != 0 {
		t.Fatalf("Request resource ID = %d, want 0", gotResourceID)
	}
	if string(resourceHash) == string(gotHash) {
		t.Fatal("idempotency digest did not include the selected resource")
	}

	if _, err := svc.RequestForResource(ctx, actor, "haircut", 1, -1, localStart, idempotencyKey); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative resource request error = %v, want ErrInvalid", err)
	}
	if _, err := svc.RequestForResource(ctx, &Actor{ID: 10, Role: domain.RolePartner}, "haircut", 1, 7, localStart, idempotencyKey); !errors.Is(err, ErrForbidden) {
		t.Fatalf("partner request error = %v, want ErrForbidden", err)
	}
}

func TestListResources(t *testing.T) {
	ctx := context.Background()
	want := []db.ServiceResource{
		{ID: 1, ServiceListingID: 9, Name: "Chair 1", Active: true},
		{ID: 2, ServiceListingID: 9, Name: "Chair 2", Active: false},
	}
	var gotListingID int
	var gotIncludeInactive bool
	svc := New(&mockBookingStore{
		listServiceResourcesFn: func(ctx context.Context, listingID int, includeInactive bool) ([]db.ServiceResource, error) {
			gotListingID, gotIncludeInactive = listingID, includeInactive
			return want, nil
		},
	})

	got, err := svc.ListResources(ctx, 9, true)
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	if gotListingID != 9 || !gotIncludeInactive {
		t.Fatalf("list args = listing %d includeInactive %v", gotListingID, gotIncludeInactive)
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("resources = %+v, want %+v", got, want)
	}
}

func TestListResourcesForActor(t *testing.T) {
	ctx := context.Background()
	want := []db.ServiceResource{{ID: 1, ServiceListingID: 9, Name: "Chair 1", Active: true}}

	for _, actor := range []*Actor{
		nil,
		{ID: 1, Role: domain.RoleUser},
		{ID: 1, Role: domain.RoleCourier},
		{ID: 0, Role: domain.RolePartner},
	} {
		svc := New(&mockBookingStore{
			listServiceResourcesForPartnerFn: func(context.Context, int, int, bool) ([]db.ServiceResource, error) {
				t.Fatal("store must not be called for a forbidden actor")
				return nil, nil
			},
		})
		if _, err := svc.ListResourcesForActor(ctx, actor, 9, true); !errors.Is(err, ErrForbidden) {
			t.Fatalf("actor %+v error = %v, want ErrForbidden", actor, err)
		}
	}

	var gotPartnerID, gotListingID int
	var gotIncludeInactive bool
	svc := New(&mockBookingStore{
		listServiceResourcesForPartnerFn: func(_ context.Context, partnerID, listingID int, includeInactive bool) ([]db.ServiceResource, error) {
			gotPartnerID, gotListingID, gotIncludeInactive = partnerID, listingID, includeInactive
			return want, nil
		},
	})
	got, err := svc.ListResourcesForActor(ctx, &Actor{ID: 11, Role: domain.RolePartner, PartnerID: 7}, 9, true)
	if err != nil {
		t.Fatalf("ListResourcesForActor: %v", err)
	}
	if gotPartnerID != 7 || gotListingID != 9 || !gotIncludeInactive {
		t.Fatalf("list args = partner %d listing %d includeInactive %v", gotPartnerID, gotListingID, gotIncludeInactive)
	}
	if len(got) != 1 || got[0].ID != want[0].ID {
		t.Fatalf("resources = %+v, want %+v", got, want)
	}

	svc = New(&mockBookingStore{
		listServiceResourcesForPartnerFn: func(context.Context, int, int, bool) ([]db.ServiceResource, error) {
			return nil, db.ErrServiceNotFound
		},
	})
	if _, err := svc.ListResourcesForActor(ctx, &Actor{ID: 11, Role: domain.RolePartner, PartnerID: 7}, 9, true); !errors.Is(err, domain.ErrServiceNotFound) {
		t.Fatalf("foreign listing error = %v, want ErrServiceNotFound", err)
	}

	var gotAdminListingID int
	adminSvc := New(&mockBookingStore{
		listServiceResourcesFn: func(_ context.Context, listingID int, includeInactive bool) ([]db.ServiceResource, error) {
			if !includeInactive {
				t.Fatal("admin list should preserve includeInactive")
			}
			gotAdminListingID = listingID
			return want, nil
		},
	})
	if _, err := adminSvc.ListResourcesForActor(ctx, &Actor{ID: 12, Role: domain.RoleAdmin}, 9, true); err != nil {
		t.Fatalf("admin ListResourcesForActor: %v", err)
	}
	if gotAdminListingID != 9 {
		t.Fatalf("admin listing id = %d, want 9", gotAdminListingID)
	}
}

func TestCreateResource(t *testing.T) {
	ctx := context.Background()
	for _, actor := range []*Actor{
		nil,
		{ID: 1, Role: domain.RoleUser},
		{ID: 1, Role: domain.RoleCourier},
		{ID: 1, Role: "unknown"},
		{ID: 0, Role: domain.RolePartner},
	} {
		svc := New(&mockBookingStore{
			createServiceResourceFn: func(ctx context.Context, partnerID, listingID int, name string) (db.ServiceResource, error) {
				t.Fatal("store must not be called for a forbidden actor")
				return db.ServiceResource{}, nil
			},
		})
		if _, err := svc.CreateResource(ctx, actor, 5, "Chair"); !errors.Is(err, ErrForbidden) {
			t.Fatalf("CreateResource actor %+v error = %v, want ErrForbidden", actor, err)
		}
	}

	svc := New(&mockBookingStore{
		createServiceResourceFn: func(ctx context.Context, partnerID, listingID int, name string) (db.ServiceResource, error) {
			t.Fatal("store must not be called for an invalid listing ID")
			return db.ServiceResource{}, nil
		},
	})
	if _, err := svc.CreateResource(ctx, &Actor{ID: 11, Role: domain.RolePartner}, 0, "Chair"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("CreateResource invalid listing error = %v, want ErrInvalid", err)
	}

	tests := []struct {
		actor         *Actor
		wantPartnerID int
	}{
		{&Actor{ID: 11, Role: domain.RolePartner}, 11},
		{&Actor{ID: 12, Role: domain.RoleAdmin}, 0},
		{&Actor{ID: 13, Role: domain.RoleStaff}, 0},
	}
	for _, tc := range tests {
		var gotPartnerID, gotListingID int
		var gotName string
		svc := New(&mockBookingStore{
			createServiceResourceFn: func(ctx context.Context, partnerID, listingID int, name string) (db.ServiceResource, error) {
				gotPartnerID, gotListingID, gotName = partnerID, listingID, name
				return db.ServiceResource{ID: 3, ServiceListingID: listingID, Name: name, Active: true}, nil
			},
		})
		got, err := svc.CreateResource(ctx, tc.actor, 5, "Chair 3")
		if err != nil {
			t.Fatalf("CreateResource actor %+v: %v", tc.actor, err)
		}
		if gotPartnerID != tc.wantPartnerID || gotListingID != 5 || gotName != "Chair 3" {
			t.Fatalf("CreateResource actor %+v args = partner %d listing %d name %q",
				tc.actor, gotPartnerID, gotListingID, gotName)
		}
		if got.ID != 3 || got.Name != "Chair 3" || !got.Active {
			t.Fatalf("created resource = %+v", got)
		}
	}

	svc = New(&mockBookingStore{
		createServiceResourceFn: func(ctx context.Context, partnerID, listingID int, name string) (db.ServiceResource, error) {
			return db.ServiceResource{}, db.ErrServiceResourceInvalid
		},
	})
	if _, err := svc.CreateResource(ctx, &Actor{ID: 11, Role: domain.RolePartner}, 5, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("CreateResource resource invalid error = %v, want ErrInvalid", err)
	}
}

func TestUpdateResource(t *testing.T) {
	ctx := context.Background()
	for _, actor := range []*Actor{
		nil,
		{ID: 1, Role: domain.RoleUser},
		{ID: 1, Role: domain.RoleCourier},
		{ID: 0, Role: domain.RoleAdmin},
	} {
		svc := New(&mockBookingStore{
			updateServiceResourceFn: func(ctx context.Context, partnerID, listingID int, resourceID int64, name string, active bool) (db.ServiceResource, error) {
				t.Fatal("store must not be called for a forbidden actor")
				return db.ServiceResource{}, nil
			},
		})
		if _, err := svc.UpdateResource(ctx, actor, 5, 2, "Chair", false); !errors.Is(err, ErrForbidden) {
			t.Fatalf("UpdateResource actor %+v error = %v, want ErrForbidden", actor, err)
		}
	}

	svc := New(&mockBookingStore{
		updateServiceResourceFn: func(ctx context.Context, partnerID, listingID int, resourceID int64, name string, active bool) (db.ServiceResource, error) {
			t.Fatal("store must not be called for invalid IDs")
			return db.ServiceResource{}, nil
		},
	})
	if _, err := svc.UpdateResource(ctx, &Actor{ID: 11, Role: domain.RolePartner}, 0, 2, "Chair", false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpdateResource invalid listing error = %v, want ErrInvalid", err)
	}
	if _, err := svc.UpdateResource(ctx, &Actor{ID: 11, Role: domain.RolePartner}, 5, 0, "Chair", false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpdateResource invalid resource error = %v, want ErrInvalid", err)
	}

	var gotPartnerID, gotListingID int
	var gotResourceID int64
	var gotName string
	var gotActive bool
	svc = New(&mockBookingStore{
		updateServiceResourceFn: func(ctx context.Context, partnerID, listingID int, resourceID int64, name string, active bool) (db.ServiceResource, error) {
			gotPartnerID, gotListingID = partnerID, listingID
			gotResourceID, gotName, gotActive = resourceID, name, active
			return db.ServiceResource{ID: resourceID, ServiceListingID: listingID, Name: name, Active: active}, nil
		},
	})
	got, err := svc.UpdateResource(ctx, &Actor{ID: 11, Role: domain.RolePartner}, 5, 2, "Senior chair", true)
	if err != nil {
		t.Fatalf("UpdateResource: %v", err)
	}
	if gotPartnerID != 11 || gotListingID != 5 || gotResourceID != 2 || gotName != "Senior chair" || !gotActive {
		t.Fatalf("UpdateResource args = partner %d listing %d resource %d name %q active %v",
			gotPartnerID, gotListingID, gotResourceID, gotName, gotActive)
	}
	if got.ID != 2 || got.Name != "Senior chair" || !got.Active {
		t.Fatalf("updated resource = %+v", got)
	}

	svc = New(&mockBookingStore{
		updateServiceResourceFn: func(ctx context.Context, partnerID, listingID int, resourceID int64, name string, active bool) (db.ServiceResource, error) {
			return db.ServiceResource{}, db.ErrLastActiveResource
		},
	})
	if _, err := svc.UpdateResource(ctx, &Actor{ID: 11, Role: domain.RolePartner}, 5, 2, "Chair", false); !errors.Is(err, ErrLastActiveResource) {
		t.Fatalf("UpdateResource last active error = %v, want ErrLastActiveResource", err)
	}

	svc = New(&mockBookingStore{
		updateServiceResourceFn: func(ctx context.Context, partnerID, listingID int, resourceID int64, name string, active bool) (db.ServiceResource, error) {
			return db.ServiceResource{}, db.ErrServiceResourceInvalid
		},
	})
	if _, err := svc.UpdateResource(ctx, &Actor{ID: 11, Role: domain.RolePartner}, 5, 2, "", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpdateResource resource invalid error = %v, want ErrInvalid", err)
	}
}

func TestResourceWriteDuplicateNameErrors(t *testing.T) {
	ctx := context.Background()
	actor := &Actor{ID: 11, Role: domain.RolePartner}

	svc := New(&mockBookingStore{
		createServiceResourceFn: func(context.Context, int, int, string) (db.ServiceResource, error) {
			return db.ServiceResource{}, db.ErrUniqueConstraint
		},
	})
	if _, err := svc.CreateResource(ctx, actor, 5, "Chair"); !errors.Is(err, ErrDuplicateResource) {
		t.Fatalf("CreateResource duplicate error = %v, want ErrDuplicateResource", err)
	}

	svc = New(&mockBookingStore{
		updateServiceResourceFn: func(context.Context, int, int, int64, string, bool) (db.ServiceResource, error) {
			return db.ServiceResource{}, db.ErrUniqueConstraint
		},
	})
	if _, err := svc.UpdateResource(ctx, actor, 5, 2, "Chair", true); !errors.Is(err, ErrDuplicateResource) {
		t.Fatalf("UpdateResource duplicate error = %v, want ErrDuplicateResource", err)
	}
}
