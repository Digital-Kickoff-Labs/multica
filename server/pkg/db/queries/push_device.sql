-- Mobile push notification endpoints (migration 762).

-- name: UpsertPushDevice :exec
-- Registers token for the caller, taking it over from any previous owner.
INSERT INTO push_device (token, user_id, platform)
VALUES (sqlc.arg('token'), sqlc.arg('user_id'), sqlc.arg('platform'))
ON CONFLICT (token) DO UPDATE SET
    user_id = EXCLUDED.user_id,
    platform = EXCLUDED.platform,
    updated_at = now();

-- name: DeletePushDeviceForUser :exec
DELETE FROM push_device
WHERE token = sqlc.arg('token') AND user_id = sqlc.arg('user_id');

-- name: DeletePushDevice :exec
-- Drops a token the push service reported as no longer registered.
DELETE FROM push_device WHERE token = $1;

-- name: ListPushDeviceTokensByUser :many
SELECT token FROM push_device WHERE user_id = $1 ORDER BY updated_at DESC;
