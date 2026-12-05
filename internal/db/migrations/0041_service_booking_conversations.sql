-- Appointment conversations belong to one specific service booking while
-- retaining the existing seller/shop participant and MLS model.
ALTER TABLE chat_conversations ADD COLUMN service_booking_id BIGINT REFERENCES service_bookings(id) ON DELETE RESTRICT;
ALTER TABLE chat_conversations ADD CONSTRAINT chat_service_booking_context_check CHECK
 (service_booking_id IS NULL OR (kind='seller' AND product_id IS NULL AND order_id IS NULL AND service_id IS NULL));
DROP INDEX chat_seller_context_key;
CREATE UNIQUE INDEX chat_seller_context_key ON chat_conversations
 (customer_user_id,partner_id,COALESCE(product_id,0),COALESCE(order_id,0),COALESCE(service_id,0),COALESCE(service_booking_id,0)) WHERE kind='seller';
CREATE INDEX chat_service_booking_idx ON chat_conversations(service_booking_id) WHERE service_booking_id IS NOT NULL;
