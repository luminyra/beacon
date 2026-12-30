-- A reservation made with an Idempotency-Key belongs to a holder: every
-- request with the same key shares it, and it is released once each of them
-- gave it up. Rows without a holder keep the rules of one request.
ALTER TABLE beacon_reservations ADD COLUMN holder text, ADD COLUMN requests text[];
CREATE INDEX beacon_reservation_requests ON beacon_reservations USING gin(requests) WHERE confirmed_at IS NULL AND released_at IS NULL;
