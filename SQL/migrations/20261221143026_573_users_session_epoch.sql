-- Session epoch (#573): users.session_epoch is stamped into the session cookie at login. An admin
-- password reset or an active/inactive toggle increments it, and a cookie carrying an older epoch is
-- treated as logged out. Existing rows get 0, which matches cookies from before this change (they
-- carry no epoch and read as 0), so nobody is signed out by the upgrade itself.
--
-- Not breaking (no schema_version bump): additive NOT NULL column with a default; an older binary
-- ignores it.
--
-- Idempotent. Applied by the migrate runner (arx_go/cmd/migrate, #91), one transaction per file.

-- +goose Up
-- +goose StatementBegin

ALTER TABLE users ADD COLUMN IF NOT EXISTS session_epoch INTEGER NOT NULL DEFAULT 0;

-- +goose StatementEnd
