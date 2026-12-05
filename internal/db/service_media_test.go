package db

import (
	"bytes"
	"errors"
	"testing"
)

func serviceImageKey(t *testing.T, s *Store, listingID int) string {
	t.Helper()
	var key string
	if err := s.DB.QueryRow(
		`SELECT COALESCE(blob_key, '') FROM service_listing_images WHERE service_listing_id=$1`,
		listingID,
	).Scan(&key); err != nil {
		t.Fatalf("read service image blob key: %v", err)
	}
	return key
}

func TestServiceListingImageBlobLifecycleAndVisibility(t *testing.T) {
	s := newTestStore(t)
	partner, owner, _ := chatShop(t, s)
	otherPartner, _, _ := chatShop(t, s)

	listing, err := s.SaveService(t.Context(), owner, serviceFixture("image-haircut"))
	chatMust(t, err)
	if listing.HasImage || listing.ImageURL != "" {
		t.Fatalf("new listing has image metadata: %+v", listing)
	}
	_, _, _, err = s.GetServiceImageBySlug(t.Context(), listing.Slug)
	chatWantError(t, err, ErrServiceNotFound)
	_, _, _, err = s.GetServiceImageForOwner(t.Context(), partner, listing.ID)
	chatWantError(t, err, ErrServiceNotFound)

	jpeg := []byte("\xff\xd8\xff\xe0first service image")
	chatMust(t, s.SaveServiceImage(t.Context(), partner, listing.ID, "image/jpeg", jpeg))

	contentType, data, updatedAt, err := s.GetServiceImageForOwner(t.Context(), partner, listing.ID)
	chatMust(t, err)
	if contentType != "image/jpeg" || !bytes.Equal(data, jpeg) || updatedAt.IsZero() {
		t.Fatalf("owner image = %q %q %v", contentType, data, updatedAt)
	}

	chatWantError(t, s.SaveServiceImage(t.Context(), otherPartner, listing.ID, "image/png", []byte("intruder")), ErrServiceNotFound)
	chatWantError(t, s.DeleteServiceImage(t.Context(), otherPartner, listing.ID), ErrServiceNotFound)
	_, _, _, err = s.GetServiceImageForOwner(t.Context(), otherPartner, listing.ID)
	chatWantError(t, err, ErrServiceNotFound)

	// Drafts expose the image to the owner but never through the public slug route.
	_, _, _, err = s.GetServiceImageBySlug(t.Context(), listing.Slug)
	chatWantError(t, err, ErrServiceNotFound)
	owned, err := s.OwnService(t.Context(), owner, listing.ID)
	chatMust(t, err)
	if !owned.HasImage || owned.ImageURL != "/services/image-haircut/image" {
		t.Fatalf("draft listing image metadata = %+v", owned)
	}

	oldKey := serviceImageKey(t, s, listing.ID)
	if oldKey == "" {
		t.Fatal("blob-backed image has no blob key")
	}
	png := []byte("\x89PNG\r\n\x1a\nsecond service image")
	chatMust(t, s.SaveServiceImage(t.Context(), partner, listing.ID, "image/png", png))
	contentType, data, _, err = s.GetServiceImageForOwner(t.Context(), partner, listing.ID)
	chatMust(t, err)
	if contentType != "image/png" || !bytes.Equal(data, png) {
		t.Fatalf("replaced owner image = %q %q", contentType, data)
	}
	newKey := serviceImageKey(t, s, listing.ID)
	if newKey == "" || newKey == oldKey {
		t.Fatalf("replacement blob key = %q, old = %q", newKey, oldKey)
	}
	exists, err := s.blobs.Exists(t.Context(), oldKey)
	chatMust(t, err)
	if exists {
		t.Fatalf("replaced blob %q was not deleted", oldKey)
	}

	listing.State = "published"
	published, err := s.SaveService(t.Context(), owner, *listing)
	chatMust(t, err)
	if !published.HasImage || published.ImageURL != "/services/image-haircut/image" {
		t.Fatalf("published listing image metadata = %+v", published)
	}
	contentType, data, _, err = s.GetServiceImageBySlug(t.Context(), published.Slug)
	chatMust(t, err)
	if contentType != "image/png" || !bytes.Equal(data, png) {
		t.Fatalf("public image = %q %q", contentType, data)
	}

	public, err := s.PublicService(t.Context(), published.Slug)
	chatMust(t, err)
	if !public.HasImage || public.ImageURL != "/services/image-haircut/image" {
		t.Fatalf("PublicService image metadata = %+v", public)
	}
	items, total, err := s.BrowseServices(t.Context(), ServiceFilter{Query: "demo", Category: "hair", Area: "west", Limit: 20})
	chatMust(t, err)
	if total != 1 || len(items) != 1 || !items[0].HasImage || items[0].ImageURL != "/services/image-haircut/image" {
		t.Fatalf("browse image metadata = total:%d items:%+v", total, items)
	}
	ownItems, ownTotal, err := s.OwnServices(t.Context(), owner, 20, 0)
	chatMust(t, err)
	if ownTotal != 1 || len(ownItems) != 1 || !ownItems[0].HasImage || ownItems[0].ImageURL != "/services/image-haircut/image" {
		t.Fatalf("own image metadata = total:%d items:%+v", ownTotal, ownItems)
	}

	archived := *published
	archived.State = "archived"
	archivedSaved, err := s.SaveService(t.Context(), owner, archived)
	chatMust(t, err)
	_, _, _, err = s.GetServiceImageBySlug(t.Context(), archivedSaved.Slug)
	chatWantError(t, err, ErrServiceNotFound)
	_, _, _, err = s.GetServiceImageForOwner(t.Context(), partner, listing.ID)
	chatMust(t, err)

	chatMust(t, s.DeleteServiceImage(t.Context(), partner, listing.ID))
	exists, err = s.blobs.Exists(t.Context(), newKey)
	chatMust(t, err)
	if exists {
		t.Fatalf("deleted blob %q still exists", newKey)
	}
	_, _, _, err = s.GetServiceImageForOwner(t.Context(), partner, listing.ID)
	chatWantError(t, err, ErrServiceNotFound)
	_, _, _, err = s.GetServiceImageBySlug(t.Context(), archivedSaved.Slug)
	chatWantError(t, err, ErrServiceNotFound)
	owned, err = s.OwnService(t.Context(), owner, listing.ID)
	chatMust(t, err)
	if owned.HasImage || owned.ImageURL != "" {
		t.Fatalf("listing retained image metadata after delete: %+v", owned)
	}
	chatMust(t, s.DeleteServiceImage(t.Context(), partner, listing.ID))
}

func TestServiceListingImageInlineStorage(t *testing.T) {
	s := newTestStore(t)
	s.blobs = nil
	partner, owner, _ := chatShop(t, s)

	listing, err := s.SaveService(t.Context(), owner, serviceFixture("inline-image-haircut"))
	chatMust(t, err)
	chatWantError(t, s.SaveServiceImage(t.Context(), partner, listing.ID, "image/gif", []byte("gif")), ErrInvalidServiceImage)

	jpeg := []byte("\xff\xd8\xff\xe0inline service image")
	chatMust(t, s.SaveServiceImage(t.Context(), partner, listing.ID, "image/jpeg", jpeg))
	var blobKey string
	var stored []byte
	if err := s.DB.QueryRow(
		`SELECT COALESCE(blob_key, ''), data FROM service_listing_images WHERE service_listing_id=$1`,
		listing.ID,
	).Scan(&blobKey, &stored); err != nil {
		t.Fatalf("read inline image: %v", err)
	}
	if blobKey != "" || !bytes.Equal(stored, jpeg) {
		t.Fatalf("inline row key=%q data=%q", blobKey, stored)
	}

	contentType, data, _, err := s.GetServiceImageForOwner(t.Context(), partner, listing.ID)
	chatMust(t, err)
	if contentType != "image/jpeg" || !bytes.Equal(data, jpeg) {
		t.Fatalf("inline owner image = %q %q", contentType, data)
	}

	png := []byte("\x89PNG\r\n\x1a\ninline replacement")
	chatMust(t, s.SaveServiceImage(t.Context(), partner, listing.ID, "image/png", png))

	listing.State = "published"
	published, err := s.SaveService(t.Context(), owner, *listing)
	chatMust(t, err)
	contentType, data, _, err = s.GetServiceImageBySlug(t.Context(), published.Slug)
	chatMust(t, err)
	if contentType != "image/png" || !bytes.Equal(data, png) {
		t.Fatalf("inline public image = %q %q", contentType, data)
	}

	chatMust(t, s.DeleteServiceImage(t.Context(), partner, listing.ID))
	var count int
	if err := s.DB.QueryRow(`SELECT count(*) FROM service_listing_images WHERE service_listing_id=$1`, listing.ID).Scan(&count); err != nil {
		t.Fatalf("count inline images: %v", err)
	}
	if count != 0 {
		t.Fatalf("inline image rows after delete = %d", count)
	}
	_, _, _, err = s.GetServiceImageForOwner(t.Context(), partner, listing.ID)
	if !errors.Is(err, ErrServiceNotFound) {
		t.Fatalf("owner image after delete error = %v", err)
	}
}
