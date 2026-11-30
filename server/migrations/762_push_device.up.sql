-- Mobile push notification endpoints. One row per device token: registering a
-- token that already exists moves it to the caller, so a phone that signs into
-- another account stops receiving the previous account's notifications.
-- Rows are removed on sign-out and when the push service reports the token as
-- no longer registered. No foreign key, per repository policy: rows whose user
-- no longer exists receive nothing because sends are keyed by user_id.
CREATE TABLE IF NOT EXISTS push_device (
    token      TEXT PRIMARY KEY,
    user_id    UUID NOT NULL,
    platform   TEXT NOT NULL CHECK (platform IN ('ios', 'android')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
