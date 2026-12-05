CREATE TABLE service_listing_images (
    service_listing_id BIGINT PRIMARY KEY REFERENCES service_listings(id) ON DELETE CASCADE,
    content_type       TEXT NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png')),
    blob_key           TEXT,
    data               BYTEA,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (blob_key IS NOT NULL OR data IS NOT NULL)
);
