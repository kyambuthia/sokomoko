package directory

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
)

type imageStore struct {
	partnerID      int
	partnerErr     error
	saveErr        error
	deleteErr      error
	publicErr      error
	ownerErr       error
	contentType    string
	data           []byte
	updatedAt      time.Time
	savedPartnerID int
	savedListingID int
	savedType      string
	savedData      []byte
	deletedPartner int
	deletedListing int
	publicSlug     string
	ownerPartnerID int
	ownerListingID int
}

func (s *imageStore) BrowseServices(context.Context, db.ServiceFilter) ([]db.ServiceListing, int, error) {
	return nil, 0, nil
}

func (s *imageStore) PublicService(context.Context, string) (*db.ServiceListing, error) {
	return nil, db.ErrServiceNotFound
}

func (s *imageStore) OwnService(context.Context, int, int) (*db.ServiceListing, error) {
	return nil, db.ErrServiceNotFound
}

func (s *imageStore) OwnServicesByState(context.Context, int, string, int, int) ([]db.ServiceListing, int, error) {
	return nil, 0, nil
}

func (s *imageStore) SaveService(context.Context, int, db.ServiceListing) (*db.ServiceListing, error) {
	return nil, db.ErrServiceNotFound
}

func (s *imageStore) PartnerIDForUser(context.Context, int) (int, error) {
	return s.partnerID, s.partnerErr
}

func (s *imageStore) SaveServiceImage(_ context.Context, partnerID, listingID int, contentType string, data []byte) error {
	s.savedPartnerID, s.savedListingID, s.savedType, s.savedData = partnerID, listingID, contentType, data
	return s.saveErr
}

func (s *imageStore) DeleteServiceImage(_ context.Context, partnerID, listingID int) error {
	s.deletedPartner, s.deletedListing = partnerID, listingID
	return s.deleteErr
}

func (s *imageStore) GetServiceImageBySlug(_ context.Context, slug string) (string, []byte, time.Time, error) {
	s.publicSlug = slug
	return s.contentType, s.data, s.updatedAt, s.publicErr
}

func (s *imageStore) GetServiceImageForOwner(_ context.Context, partnerID, listingID int) (string, []byte, time.Time, error) {
	s.ownerPartnerID, s.ownerListingID = partnerID, listingID
	return s.contentType, s.data, s.updatedAt, s.ownerErr
}

func partnerActor() *Actor { return &Actor{ID: 11, Role: domain.RolePartner} }

func TestServiceImageHappyPaths(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	jpeg := []byte("\xff\xd8\xff\xe0image")
	st := &imageStore{partnerID: 7, contentType: "image/jpeg", data: jpeg, updatedAt: now}
	svc := New(st)
	actor := partnerActor()

	if err := svc.SaveImage(t.Context(), actor, 42, "image/jpeg", jpeg); err != nil {
		t.Fatalf("SaveImage() error = %v", err)
	}
	if st.savedPartnerID != 7 || st.savedListingID != 42 || st.savedType != "image/jpeg" || !bytes.Equal(st.savedData, jpeg) {
		t.Fatalf("SaveImage() store call = partner:%d listing:%d type:%q data:%q", st.savedPartnerID, st.savedListingID, st.savedType, st.savedData)
	}

	if err := svc.DeleteImage(t.Context(), actor, 42); err != nil {
		t.Fatalf("DeleteImage() error = %v", err)
	}
	if st.deletedPartner != 7 || st.deletedListing != 42 {
		t.Fatalf("DeleteImage() store call = partner:%d listing:%d", st.deletedPartner, st.deletedListing)
	}

	contentType, data, updatedAt, err := svc.PublicImage(t.Context(), "demo-haircut")
	if err != nil {
		t.Fatalf("PublicImage() error = %v", err)
	}
	if contentType != "image/jpeg" || !bytes.Equal(data, jpeg) || !updatedAt.Equal(now) || st.publicSlug != "demo-haircut" {
		t.Fatalf("PublicImage() = %q %q %v slug:%q", contentType, data, updatedAt, st.publicSlug)
	}

	contentType, data, updatedAt, err = svc.OwnerImage(t.Context(), actor, 42)
	if err != nil {
		t.Fatalf("OwnerImage() error = %v", err)
	}
	if contentType != "image/jpeg" || !bytes.Equal(data, jpeg) || !updatedAt.Equal(now) || st.ownerPartnerID != 7 || st.ownerListingID != 42 {
		t.Fatalf("OwnerImage() = %q %q %v partner:%d listing:%d", contentType, data, updatedAt, st.ownerPartnerID, st.ownerListingID)
	}
}

func TestServiceImageRejectsInvalidContentBeforeStore(t *testing.T) {
	st := &imageStore{partnerID: 7}
	for _, tc := range []struct {
		name        string
		contentType string
		data        []byte
	}{
		{name: "gif", contentType: "image/gif", data: []byte("gif")},
		{name: "webp", contentType: "image/webp", data: []byte("webp")},
		{name: "empty jpeg", contentType: "image/jpeg"},
		{name: "empty png", contentType: "image/png", data: []byte{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := New(st).SaveImage(t.Context(), partnerActor(), 42, tc.contentType, tc.data); !errors.Is(err, ErrInvalid) {
				t.Fatalf("SaveImage(%q, %d bytes) error = %v, want ErrInvalid", tc.contentType, len(tc.data), err)
			}
		})
	}
	if st.savedListingID != 0 {
		t.Fatal("invalid image reached store")
	}
}

func TestServiceImageRejectsNonPartnerAndUnauthorizedActors(t *testing.T) {
	actors := []*Actor{nil, {ID: 1, Role: domain.RoleUser}, {ID: 1, Role: domain.RoleAdmin}, {ID: 1, Role: domain.RoleCourier}, {ID: 0, Role: domain.RolePartner}}
	for _, actor := range actors {
		svc := New(&imageStore{partnerID: 7})
		if err := svc.SaveImage(t.Context(), actor, 42, "image/png", []byte("png")); !errors.Is(err, ErrForbidden) {
			t.Fatalf("SaveImage(%+v) error = %v, want ErrForbidden", actor, err)
		}
		if err := svc.DeleteImage(t.Context(), actor, 42); !errors.Is(err, ErrForbidden) {
			t.Fatalf("DeleteImage(%+v) error = %v, want ErrForbidden", actor, err)
		}
		if _, _, _, err := svc.OwnerImage(t.Context(), actor, 42); !errors.Is(err, ErrForbidden) {
			t.Fatalf("OwnerImage(%+v) error = %v, want ErrForbidden", actor, err)
		}
	}

	// A partner login without an active partner membership cannot write images.
	st := &imageStore{}
	svc := New(st)
	if err := svc.SaveImage(t.Context(), partnerActor(), 42, "image/png", []byte("png")); !errors.Is(err, ErrForbidden) {
		t.Fatalf("SaveImage() without active partner error = %v, want ErrForbidden", err)
	}
	if st.savedListingID != 0 {
		t.Fatal("unauthorized image reached store")
	}

	// The store enforces listing ownership and its error is returned unchanged.
	st = &imageStore{partnerID: 7, saveErr: db.ErrServiceNotFound, ownerErr: db.ErrServiceNotFound}
	svc = New(st)
	if err := svc.SaveImage(t.Context(), partnerActor(), 42, "image/png", []byte("png")); !errors.Is(err, db.ErrServiceNotFound) {
		t.Fatalf("SaveImage() unauthorized listing error = %v, want ErrServiceNotFound", err)
	}
	if _, _, _, err := svc.OwnerImage(t.Context(), partnerActor(), 42); !errors.Is(err, db.ErrServiceNotFound) {
		t.Fatalf("OwnerImage() unauthorized listing error = %v, want ErrServiceNotFound", err)
	}
}

func TestServiceImageRejectsInvalidSlugBeforeStore(t *testing.T) {
	st := &imageStore{contentType: "image/png", data: []byte("png")}
	for _, key := range []string{"", "Demo Haircut", "-demo", "demo--haircut", "demo_haircut", "demo/image", "demo-haircut\n"} {
		if _, _, _, err := New(st).PublicImage(t.Context(), key); !errors.Is(err, db.ErrServiceNotFound) {
			t.Fatalf("PublicImage(%q) error = %v, want ErrServiceNotFound", key, err)
		}
	}
	if st.publicSlug != "" {
		t.Fatalf("invalid slug reached store: %q", st.publicSlug)
	}
}
