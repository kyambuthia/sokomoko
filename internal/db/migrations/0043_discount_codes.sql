CREATE TABLE discount_codes (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code               TEXT NOT NULL CHECK (char_length(code) BETWEEN 2 AND 40),
    kind               TEXT NOT NULL CHECK (kind IN ('percent', 'fixed')),
    amount_value       BIGINT NOT NULL CHECK (amount_value > 0),
    min_subtotal_cents BIGINT NOT NULL DEFAULT 0 CHECK (min_subtotal_cents >= 0),
    max_uses           INTEGER CHECK (max_uses IS NULL OR max_uses > 0),
    uses_count         INTEGER NOT NULL DEFAULT 0 CHECK (uses_count >= 0),
    active             BOOLEAN NOT NULL DEFAULT TRUE,
    expires_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (kind <> 'percent' OR amount_value <= 100)
);

CREATE UNIQUE INDEX discount_codes_code_lower_key ON discount_codes (lower(code));

CREATE TRIGGER discount_codes_set_updated_at BEFORE UPDATE ON discount_codes
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE orders ADD COLUMN IF NOT EXISTS discount_code TEXT NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS discount_cents BIGINT NOT NULL DEFAULT 0 CHECK (discount_cents >= 0 AND discount_cents <= subtotal_cents);
ALTER TABLE orders DROP CONSTRAINT IF EXISTS orders_total_matches;
ALTER TABLE orders ADD CONSTRAINT orders_total_matches CHECK (total_cents = subtotal_cents - discount_cents + shipping_cents + tax_cents);

ALTER TABLE checkouts ADD COLUMN IF NOT EXISTS discount_code TEXT NOT NULL DEFAULT '';
ALTER TABLE checkouts ADD COLUMN IF NOT EXISTS discount_cents BIGINT NOT NULL DEFAULT 0 CHECK (discount_cents >= 0 AND discount_cents <= subtotal_cents);
ALTER TABLE checkouts DROP CONSTRAINT IF EXISTS checkouts_total_matches;
ALTER TABLE checkouts ADD CONSTRAINT checkouts_total_matches CHECK (total_cents = subtotal_cents - discount_cents + shipping_cents + tax_cents);
